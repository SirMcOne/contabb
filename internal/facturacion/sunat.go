package facturacion

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/beevik/etree"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/see"
)

// canalSunat sends vouchers straight to SUNAT: contabb builds the UBL XML,
// signs it with the company's certificate and keeps the XML and the CDR.
type canalSunat struct {
	cli                *see.Cliente
	cert               *see.Certificado
	emisor             see.Emisor
	cuentaDetracciones string
}

func (s *Service) canalSunat(c Config) (Canal, error) {
	if s.caja == nil {
		return nil, contab.ValidationError{"el servidor no tiene clave maestra para leer las credenciales"}
	}
	if c.SolUsuario == "" || c.solClave == nil || c.certificado == nil {
		return nil, contab.ValidationError{"falta el usuario secundario SOL, su clave o el certificado en la configuración de facturación"}
	}
	clave, err := s.caja.Descifrar(c.solClave, contexto(c.EmpresaID, "sol_clave"))
	if err != nil {
		return nil, err
	}
	pfx, err := s.caja.Descifrar(c.certificado, contexto(c.EmpresaID, "certificado"))
	if err != nil {
		return nil, err
	}
	var pfxClave []byte
	if c.certificadoClave != nil {
		if pfxClave, err = s.caja.Descifrar(c.certificadoClave, contexto(c.EmpresaID, "certificado_clave")); err != nil {
			return nil, err
		}
	}
	cert, err := see.LeerPFX(pfx, string(pfxClave))
	if err != nil {
		return nil, contab.ValidationError{err.Error()}
	}
	if !cert.Vigente() {
		return nil, contab.ValidationError{"el certificado digital venció el " + cert.Vence().Format("02/01/2006")}
	}
	usuario := strings.ToUpper(c.SolUsuario)
	if !strings.HasPrefix(usuario, c.ruc) {
		usuario = c.ruc + usuario // SUNAT expects RUC + secondary user
	}
	url := see.URLBeta
	if c.Ambiente == "produccion" {
		url = see.URLProduccion
	}
	return canalSunat{
		cli:  see.NuevoCliente(url, usuario, string(clave)),
		cert: cert,
		emisor: see.Emisor{RUC: c.ruc, RazonSocial: c.razonSocial, NombreComercial: c.NombreComercial, Ubigeo: c.Ubigeo,
			Direccion: c.Direccion, Urbanizacion: c.Urbanizacion, Distrito: c.Distrito, Provincia: c.Provincia,
			Departamento: c.Departamento, Establecimiento: c.Establecimiento},
		cuentaDetracciones: c.CuentaDetracciones,
	}, nil
}

func (k canalSunat) Emitir(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	res, err := k.Firmar(ctx, v)
	if err != nil {
		return Resultado{}, err
	}
	return k.EnviarFirmado(ctx, v, res.XMLFirmado, res.Hash)
}

// Firmar builds the voucher's UBL XML and signs it, without sending it.
func (k canalSunat) Firmar(ctx context.Context, v *cpe.Comprobante) (Resultado, error) {
	w := *v
	if w.Detraccion {
		if k.cuentaDetracciones == "" {
			return Resultado{}, contab.ValidationError{"registre la cuenta de detracciones del Banco de la Nación en la configuración"}
		}
		w.Extra = map[string]any{"cuenta_detracciones": k.cuentaDetracciones}
	}
	doc, err := see.XML(k.emisor, &w)
	if err != nil {
		return Resultado{}, contab.ValidationError{err.Error()}
	}
	firmado, hash, err := see.Firmar(doc, k.cert)
	if err != nil {
		return Resultado{}, err
	}
	return Resultado{Estado: Firmado, XMLFirmado: firmado, Hash: hash}, nil
}

// EnviarFirmado sends a voucher signed before and reads SUNAT's CDR.
func (k canalSunat) EnviarFirmado(ctx context.Context, v *cpe.Comprobante, firmado []byte, hash string) (Resultado, error) {
	res := Resultado{XMLFirmado: firmado, Hash: hash}
	cdr, err := k.cli.EnviarComprobante(ctx, see.Nombre(k.emisor.RUC, v), firmado)
	var f *see.Fault
	if errors.As(err, &f) && f.Rechazo() {
		res.Estado, res.Codigo, res.Descripcion, res.Respuesta = Rechazado, f.Codigo, f.Mensaje, map[string]string{"codigo": f.Codigo, "mensaje": f.Mensaje}
		return res, nil
	}
	if err != nil {
		return Resultado{}, err // exception (0100-1999) or network: the voucher can be sent again unchanged
	}
	res.CDRZip, res.Codigo = cdr.Zip, cdr.Codigo
	res.Descripcion = strings.TrimSpace(cdr.Descripcion + " " + strings.Join(cdr.Notas, " "))
	res.Respuesta = map[string]any{"codigo": cdr.Codigo, "descripcion": cdr.Descripcion, "notas": cdr.Notas}
	res.Estado = Rechazado
	if cdr.Aceptado() {
		res.Estado = Aceptado
	}
	return res, nil
}

func (k canalSunat) Consultar(ctx context.Context, tipo, serie string, numero int) (Resultado, error) {
	return Resultado{}, contab.ValidationError{"en el envío directo la respuesta de SUNAT (CDR) llega al emitir y ya quedó guardada"}
}

// Anular sends a comunicación de baja (invoices) or a resumen diario with
// status 3 (sales slips); SUNAT answers with a ticket.
func (k canalSunat) Anular(ctx context.Context, v *cpe.Comprobante, motivo, idBaja string) (Resultado, error) {
	if idBaja == "" {
		return Resultado{}, errors.New("falta el identificador de la baja")
	}
	hoy := time.Now().Format("2006-01-02")
	var doc *etree.Document
	var err error
	if see.TipoBaja(v) == "RC" {
		doc, err = see.XMLResumen(k.emisor, idBaja, hoy, []*cpe.Comprobante{v}, 3)
	} else {
		doc, err = see.XMLBaja(k.emisor, idBaja, hoy, []*cpe.Comprobante{v}, motivo)
	}
	if err != nil {
		return Resultado{}, contab.ValidationError{err.Error()}
	}
	firmado, _, err := see.Firmar(doc, k.cert)
	if err != nil {
		return Resultado{}, err
	}
	ticket, err := k.cli.EnviarResumen(ctx, k.emisor.RUC+"-"+idBaja, firmado)
	var f *see.Fault
	if errors.As(err, &f) && f.Rechazo() {
		return Resultado{Estado: Rechazado, Codigo: f.Codigo, Descripcion: f.Mensaje}, nil
	}
	if err != nil {
		return Resultado{}, err
	}
	return Resultado{Estado: BajaPendiente, Ticket: ticket, Descripcion: idBaja + " enviada, ticket " + ticket,
		Respuesta: map[string]string{"id": idBaja, "ticket": ticket}}, nil
}

func (k canalSunat) ConsultarAnulacion(ctx context.Context, v *cpe.Comprobante, ticket string) (Resultado, error) {
	if ticket == "" {
		return Resultado{}, contab.ValidationError{"la baja no tiene ticket de SUNAT"}
	}
	estado, cdr, err := k.cli.ConsultarTicket(ctx, ticket)
	var f *see.Fault
	if errors.As(err, &f) && f.Rechazo() {
		return Resultado{Estado: Rechazado, Codigo: f.Codigo, Descripcion: f.Mensaje}, nil
	}
	if err != nil {
		return Resultado{}, err
	}
	res := Resultado{Ticket: ticket, CDRZip: cdr.Zip, Codigo: cdr.Codigo,
		Descripcion: strings.TrimSpace(cdr.Descripcion + " " + strings.Join(cdr.Notas, " ")),
		Respuesta:   map[string]any{"ticket": ticket, "estado": estado, "codigo": cdr.Codigo, "descripcion": cdr.Descripcion}}
	switch {
	case estado == see.TicketEnProceso:
		res.Estado, res.Descripcion = BajaPendiente, "SUNAT aún procesa la baja (ticket "+ticket+")"
	case estado == see.TicketAceptado && cdr.Aceptado():
		res.Estado = Anulado
	default:
		res.Estado = Rechazado
	}
	return res, nil
}
