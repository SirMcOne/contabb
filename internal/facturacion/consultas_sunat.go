package facturacion

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/sunatapi"
	"contabb/internal/money"
)

// credencialesAPI decrypts the company's SUNAT API client and SOL user.
func (s *Service) credencialesAPI(ctx context.Context, empresa int) (sunatapi.Credenciales, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return sunatapi.Credenciales{}, err
	}
	cr := sunatapi.Credenciales{ClientID: cfg.APIClientID, RUC: cfg.ruc, Usuario: cfg.SolUsuario}
	if cfg.ruc == "" {
		return cr, contab.ValidationError{"la empresa no tiene RUC registrado"}
	}
	if cfg.apiSecreto == nil && cfg.solClave == nil {
		return cr, nil // sunatapi explains what is missing
	}
	if s.caja == nil {
		return cr, contab.ValidationError{"el servidor no tiene clave maestra para leer las credenciales"}
	}
	if cfg.apiSecreto != nil {
		v, err := s.caja.Descifrar(cfg.apiSecreto, contexto(empresa, "api_client_secret"))
		if err != nil {
			return cr, err
		}
		cr.ClientSecret = string(v)
	}
	if cfg.solClave != nil {
		v, err := s.caja.Descifrar(cfg.solClave, contexto(empresa, "sol_clave"))
		if err != nil {
			return cr, err
		}
		cr.Clave = string(v)
	}
	return cr, nil
}

// errorSUNAT turns an answer of SUNAT's APIs into a message for the user.
func errorSUNAT(err error) error {
	if e, ok := err.(*sunatapi.Error); ok {
		return contab.ValidationError{e.Error()}
	}
	return err
}

// TicketSIRE is a SIRE proposal SUNAT was still preparing when last checked.
type TicketSIRE struct {
	Ticket             string
	Estado             string
	Pedido, Consultado time.Time
}

// vigenciaTicket is how long a pending ticket is checked again before a
// new proposal is asked for.
const vigenciaTicket = 3 * 24 * time.Hour

// TicketPendienteSIRE returns the pending ticket of the month's proposal,
// if there is one still in force.
func (s *Service) TicketPendienteSIRE(ctx context.Context, empresa int, libro string, anio, mes int) (*TicketSIRE, error) {
	var t TicketSIRE
	err := s.pool.QueryRow(ctx, `SELECT ticket, estado, pedido, consultado FROM sire_tickets
		WHERE empresa_id=$1 AND libro=$2 AND periodo=$3 AND pedido > now() - $4::interval`,
		empresa, libro, fmt.Sprintf("%04d%02d", anio, mes), fmt.Sprintf("%d seconds", int(vigenciaTicket.Seconds()))).
		Scan(&t.Ticket, &t.Estado, &t.Pedido, &t.Consultado)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// PropuestaSIRE downloads the month's SIRE proposal of the sales (libro
// "V") or purchases ("C") register, as SUNAT gives it. A ticket SUNAT is
// still preparing is kept and checked on the next call instead of asking
// for a new proposal, unless nuevo is set.
func (s *Service) PropuestaSIRE(ctx context.Context, empresa int, libro string, anio, mes int, nuevo bool) ([]byte, error) {
	cr, err := s.credencialesAPI(ctx, empresa)
	if err != nil {
		return nil, err
	}
	l := sunatapi.RVIE
	if libro == "C" {
		l = sunatapi.RCE
	}
	periodo := fmt.Sprintf("%04d%02d", anio, mes)
	var ticket string
	if !nuevo {
		t, err := s.TicketPendienteSIRE(ctx, empresa, libro, anio, mes)
		if err != nil {
			return nil, err
		}
		if t != nil {
			ticket = t.Ticket
		}
	}
	data, err := s.api.Propuesta(ctx, cr, l, periodo, ticket)
	var pend *sunatapi.TicketPendiente
	if errors.As(err, &pend) {
		if _, err := s.pool.Exec(ctx, `INSERT INTO sire_tickets (empresa_id, libro, periodo, ticket, estado) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (empresa_id, libro, periodo) DO UPDATE SET estado=EXCLUDED.estado, consultado=now(),
				pedido=CASE WHEN sire_tickets.ticket = EXCLUDED.ticket THEN sire_tickets.pedido ELSE now() END, ticket=EXCLUDED.ticket`,
			empresa, libro, periodo, pend.Ticket, pend.Estado); err != nil {
			return nil, err
		}
		return nil, contab.ValidationError{pend.Error()}
	}
	// done, failed or no longer known to SUNAT: the next call asks anew
	if err == nil || ticket != "" {
		if _, err := s.pool.Exec(ctx, `DELETE FROM sire_tickets WHERE empresa_id=$1 AND libro=$2 AND periodo=$3`, empresa, libro, periodo); err != nil {
			return nil, err
		}
	}
	return data, errorSUNAT(err)
}

// tiposValidables maps SUNAT table 10 to the codes of the validity query:
// invoices, sales receipts, purchase settlements, credit and debit notes
// and fee receipts.
var tiposValidables = map[string]string{"01": "01", "03": "03", "04": "04", "07": "07", "08": "08", "02": "R1"}

// MaxValidar bounds the documents checked in one run (SUNAT answers one
// voucher per request).
const MaxValidar = 200

// ResultadoValidez sums up a run of ValidarRegistros.
type ResultadoValidez struct {
	Consultados, Validos int
	Observados           []string // documents SUNAT does not hold as valid
	Errores              []string
	Omitidos             int // not checkable (no RUC, other document types) or beyond MaxValidar
}

// ValidarRegistros checks with SUNAT the vouchers of a register month
// (libro "C" purchases, "V" sales) not yet known as valid, and stores the
// answer on each document.
func (s *Service) ValidarRegistros(ctx context.Context, empresa int, libro string, anio, mes int) (ResultadoValidez, error) {
	var res ResultadoValidez
	cr, err := s.credencialesAPI(ctx, empresa)
	if err != nil {
		return res, err
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id, COALESCE(t.codigo_fiscal, ''), r.serie, r.numero, r.fecha_emision, r.doc_identidad_tipo,
			r.doc_identidad, r.moneda, abs(r.total)::text, c.estado = 'A'
		FROM registros r JOIN comprobantes c ON c.id = r.comprobante_id
			LEFT JOIN tablas_generales t ON t.empresa_id = r.empresa_id AND t.tabla = '`+contab.TablaTiposDocumento+`' AND t.clave = r.tipo_doc
		WHERE r.empresa_id=$1 AND r.libro=$2 AND r.anio=$3 AND r.mes=$4 AND r.validez NOT IN ('1', '3')
		ORDER BY r.fecha_emision, r.id`, empresa, libro, anio, mes)
	if err != nil {
		return res, err
	}
	type doc struct {
		id                    int64
		q                     sunatapi.Consulta
		nombre                string
		tipoID, docID, moneda string
		anulado               bool
		total                 money.Amount
	}
	var docs []doc
	for rows.Next() {
		var d doc
		var fiscal string
		if err := rows.Scan(&d.id, &fiscal, &d.q.Serie, &d.q.Numero, &d.q.Fecha, &d.tipoID, &d.docID, &d.moneda, &d.total, &d.anulado); err != nil {
			rows.Close()
			return res, err
		}
		d.nombre = strings.TrimSpace(fiscal + " " + d.q.Serie + "-" + d.q.Numero)
		tipo, ok := tiposValidables[fiscal]
		d.q.Tipo = tipo
		d.q.RUCEmisor = d.docID // purchases: the supplier issued it
		if libro == "V" {
			d.q.RUCEmisor = cr.RUC
		}
		if !ok || d.anulado || len(d.q.RUCEmisor) != 11 || (libro == "C" && d.tipoID != "6") {
			res.Omitidos++
			continue
		}
		if d.moneda == "MN" {
			d.q.Monto = d.total.String() // in foreign currency the register holds soles: send no amount
		}
		docs = append(docs, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	if len(docs) > MaxValidar {
		res.Omitidos += len(docs) - MaxValidar
		docs = docs[:MaxValidar]
	}
	if len(docs) == 0 {
		return res, nil
	}
	v, err := s.api.Validador(ctx, cr)
	if err != nil {
		return res, errorSUNAT(err)
	}
	for _, d := range docs {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		r, err := v.Validar(ctx, d.q)
		res.Consultados++
		estado, detalle := "", ""
		if err != nil {
			detalle = "No se pudo consultar: " + err.Error()
			res.Errores = append(res.Errores, d.nombre+": "+err.Error())
		} else {
			estado, detalle = r.Estado, r.Descripcion()
			if r.Valido() {
				res.Validos++
			} else {
				res.Observados = append(res.Observados, d.nombre+": "+detalle)
			}
		}
		if _, err := s.pool.Exec(ctx, `UPDATE registros SET validez=$3, validez_detalle=$4, validado=$5 WHERE empresa_id=$1 AND id=$2`,
			empresa, d.id, estado, detalle, time.Now()); err != nil {
			return res, err
		}
	}
	return res, nil
}
