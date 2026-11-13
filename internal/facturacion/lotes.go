package facturacion

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
)

// Firmador is a channel that can sign a voucher now and send it later
// (the direct channel: an OSE signs and sends in the same call).
type Firmador interface {
	Firmar(ctx context.Context, v *cpe.Comprobante) (Resultado, error)
	EnviarFirmado(ctx context.Context, v *cpe.Comprobante, firmado []byte, hash string) (Resultado, error)
}

// LimiteEnvio is the last day to send a voucher issued on fecha.
func LimiteEnvio(fecha time.Time) time.Time { return fecha.AddDate(0, 0, PlazoEnvio) }

func (s *Service) firmador(cfg Config) (Firmador, error) {
	if cfg.Canal != "sunat" {
		return nil, contab.ValidationError{"firmar sin enviar solo es posible con el envío directo a SUNAT; con NUBEFACT el comprobante se firma y envía a la vez"}
	}
	canal, err := s.canal(cfg)
	if err != nil {
		return nil, err
	}
	f, ok := canal.(Firmador)
	if !ok {
		return nil, contab.ValidationError{"el canal de envío no firma sin enviar"}
	}
	return f, nil
}

// Firmar numbers a draft and signs it without sending it: it can be
// printed and handed to the customer at once, and is sent to SUNAT later
// (Enviar, EnviarLote) within the term. The provision entry is posted
// when SUNAT receives it.
func (s *Service) Firmar(ctx context.Context, empresa int, id int64) error {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return err
	}
	f, err := s.firmador(cfg)
	if err != nil {
		return err
	}
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return err
	}
	if d.Estado != Borrador {
		return contab.ValidationError{"solo se firman los borradores"}
	}
	v, err := s.numerar(ctx, empresa, id, cfg, d.Datos)
	if err != nil {
		return err
	}
	res, err := f.Firmar(ctx, &v)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE cpe SET estado=$3, canal=$4, xml_firmado=$5, hash=$6, sunat_descripcion='', modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa, Firmado, cfg.Canal, res.XMLFirmado, res.Hash)
	return err
}

// Enviar sends to SUNAT a voucher signed before, exactly as it was
// signed, and records the answer as Emitir does.
func (s *Service) Enviar(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", err
	}
	f, err := s.firmador(cfg)
	if err != nil {
		return "", err
	}
	return s.enviarFirmado(ctx, empresa, usuario, id, cfg, f)
}

func (s *Service) enviarFirmado(ctx context.Context, empresa, usuario int, id int64, cfg Config, f Firmador) (string, error) {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if d.Estado != Firmado {
		return "", contab.ValidationError{"el comprobante no está firmado pendiente de envío"}
	}
	var xml []byte
	if err := s.pool.QueryRow(ctx, `SELECT xml_firmado FROM cpe WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&xml); err != nil || len(xml) == 0 {
		return "", contab.ValidationError{"el comprobante no tiene el XML firmado"}
	}
	v := d.Datos
	v.EnviarCliente = v.EnviarCliente || cfg.EnviarCliente
	res, err := f.EnviarFirmado(ctx, &v, xml, d.Hash)
	if err != nil {
		s.pool.Exec(ctx, `UPDATE cpe SET sunat_descripcion=$3, modificado=now() WHERE id=$1 AND empresa_id=$2`, id, empresa,
			"No se envió: "+err.Error())
		return "", fmt.Errorf("no se envió: %w", err)
	}
	return s.enviado(ctx, empresa, usuario, id, cfg, v, res)
}

// PorEnviar is a signed voucher still to be sent.
type PorEnviar struct {
	ID            int64
	Tipo, Serie   string
	Numero        int
	Fecha         time.Time
	ClienteDoc    string
	ClienteNombre string
	Moneda, Total string
	Descripcion   string // last failed attempt, if any
}

// Limite is the last day to send it.
func (p PorEnviar) Limite() time.Time { return LimiteEnvio(p.Fecha) }

// DiasRestantes counts the days left to send it as of hoy (negative once
// the term is over).
func (p PorEnviar) DiasRestantes(hoy time.Time) int {
	h := time.Date(hoy.Year(), hoy.Month(), hoy.Day(), 0, 0, 0, 0, time.UTC)
	return int(p.Limite().Sub(h).Hours() / 24)
}

// PorEnviarLista lists the company's signed vouchers still to be sent, by
// date of issue and number.
func (s *Service) PorEnviarLista(ctx context.Context, empresa int) ([]PorEnviar, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, tipo, serie, numero, fecha_emision, cliente_doc, cliente_nombre, moneda, total::text,
			COALESCE(sunat_descripcion, '')
		FROM cpe WHERE empresa_id=$1 AND estado=$2 ORDER BY fecha_emision, serie, numero`, empresa, Firmado)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PorEnviar])
}

// ResultadoLote sums up a batch sending.
type ResultadoLote struct {
	Enviados, Aceptados, Rechazados int
	Avisos                          []string
}

// EnviarLote sends signed vouchers one by one (in order of issue) and
// reports what happened to each; a voucher that cannot be sent stays
// signed to try again.
func (s *Service) EnviarLote(ctx context.Context, empresa, usuario int, ids []int64) (ResultadoLote, error) {
	var res ResultadoLote
	if len(ids) == 0 {
		return res, contab.ValidationError{"elija los comprobantes a enviar"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return res, err
	}
	f, err := s.firmador(cfg)
	if err != nil {
		return res, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, serie || '-' || numero FROM cpe WHERE empresa_id=$1 AND id = ANY($2) AND estado=$3
		ORDER BY fecha_emision, serie, numero`, empresa, ids, Firmado)
	if err != nil {
		return res, err
	}
	type doc struct {
		id     int64
		nombre string
	}
	docs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (doc, error) {
		var d doc
		return d, r.Scan(&d.id, &d.nombre)
	})
	if err != nil {
		return res, err
	}
	for _, d := range docs {
		if ctx.Err() != nil {
			break
		}
		aviso, err := s.enviarFirmado(ctx, empresa, usuario, d.id, cfg, f)
		if err != nil {
			res.Avisos = append(res.Avisos, d.nombre+": "+err.Error())
			continue
		}
		res.Enviados++
		var estado string
		s.pool.QueryRow(ctx, `SELECT estado FROM cpe WHERE id=$1`, d.id).Scan(&estado)
		switch estado {
		case Aceptado:
			res.Aceptados++
		case Rechazado:
			res.Rechazados++
		}
		if aviso != "" {
			res.Avisos = append(res.Avisos, d.nombre+": "+aviso)
		}
	}
	return res, nil
}

// EmitirOFirmar issues a draft. With the direct channel it signs it first
// and sends it only if enviar says so; a sending that fails leaves it
// signed too (numbered, with its hash, ready to print) to send later from
// «Pendientes de envío» instead of a draft. firmado tells that it was
// signed and not sent. An OSE signs and sends in one call: there it is
// always sent, and a failure leaves the draft as Emitir does.
func (s *Service) EmitirOFirmar(ctx context.Context, empresa, usuario int, id int64, enviar bool) (aviso string, firmado bool, err error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return "", false, err
	}
	if cfg.Canal != "sunat" {
		aviso, err = s.Emitir(ctx, empresa, usuario, id)
		return aviso, false, err
	}
	if err := s.Firmar(ctx, empresa, id); err != nil {
		return "", false, err
	}
	if !enviar {
		return "", true, nil
	}
	aviso, err = s.Enviar(ctx, empresa, usuario, id)
	return aviso, err != nil, err
}
