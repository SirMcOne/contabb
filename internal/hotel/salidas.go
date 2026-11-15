package hotel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// ---- adelantos ----

// Adelanto is a deposit received at the reception till for a booking or a
// stay. It is the customer's advance until a check-out applies it.
type Adelanto struct {
	ID, VentaID int64
	Fecha       time.Time
	Importe     money.Amount
	Documento   string // the booking's or the stay's code
	Comprobante string // its own voucher, when it has one
	Medios      string
	CpeID       int64  // the voucher it was applied to
	Aplicado    string // that voucher's series and number
	Usuario     string
}

func (s *Service) adelantos(ctx context.Context, empresa int, reserva, estadia int64) ([]Adelanto, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.venta_id, a.fecha, a.importe, v.anticipo_doc,
			COALESCE((SELECT x.serie || '-' || COALESCE(x.numero::text, 'borrador') FROM cpe x WHERE x.id = v.cpe_id), ''),
			COALESCE((SELECT string_agg(p.medio, ', ' ORDER BY p.medio) FROM pos_pagos p WHERE p.venta_id = v.id), ''),
			COALESCE(v.aplica_cpe_id, 0), COALESCE(c.serie || '-' || COALESCE(c.numero::text, 'borrador'), ''), COALESCE(u.alias, '')
		FROM hot_adelantos a JOIN pos_ventas v ON v.id = a.venta_id LEFT JOIN cpe c ON c.id = v.aplica_cpe_id
			LEFT JOIN usuarios u ON u.id = a.usuario_id
		WHERE a.empresa_id=$1 AND (a.reserva_id=$2 OR a.estadia_id=$3) ORDER BY a.id`, empresa, reserva, estadia)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Adelanto])
	for i := range list {
		list[i].Medios = nombresMedios(list[i].Medios)
	}
	return list, err
}

// nombresMedios turns "efectivo, tarjeta" into the means' names.
func nombresMedios(codigos string) string {
	var out []string
	for _, c := range strings.Split(codigos, ", ") {
		if c != "" {
			out = append(out, pos.NombreMedio[c])
		}
	}
	return strings.Join(out, ", ")
}

// AdelantosReserva lists the deposits of a booking.
func (s *Service) AdelantosReserva(ctx context.Context, empresa int, reserva int64) ([]Adelanto, error) {
	return s.adelantos(ctx, empresa, reserva, 0)
}

// AdelantosEstadia lists the deposits of a stay and of its booking.
func (s *Service) AdelantosEstadia(ctx context.Context, empresa int, e Estadia) ([]Adelanto, error) {
	return s.adelantos(ctx, empresa, e.ReservaID, e.ID)
}

// PorAplicar adds up the deposits not applied yet and lists their sales.
func PorAplicar(list []Adelanto) (money.Amount, []int64) {
	var t money.Amount
	var ventas []int64
	for _, a := range list {
		if a.CpeID == 0 {
			t += a.Importe
			ventas = append(ventas, a.VentaID)
		}
	}
	return t, ventas
}

// turnoRecepcion is the open shift of the reception till.
func (s *Service) turnoRecepcion(ctx context.Context, empresa int) (int64, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	if cfg.CajaID == 0 {
		return 0, contab.ValidationError{"indique la caja de la recepción en la configuración del hotel"}
	}
	t, err := s.pos.TurnoAbierto(ctx, empresa, cfg.CajaID)
	if err == nil && t == 0 {
		err = contab.ValidationError{"abra un turno en la caja de la recepción (Punto de venta → Turnos) para cobrar"}
	}
	return t, err
}

// CobrarAdelanto receives a deposit for a booking (reserva) or a stay
// (estadia) at the reception till's open shift, in the name of who pays,
// with its voucher of the advance service: at a lodging the IGV is due when
// the deposit is received.
func (s *Service) CobrarAdelanto(ctx context.Context, empresa, usuario int, reserva, estadia int64, importe money.Amount, pagos []pos.Pago) (pos.Resultado, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return pos.Resultado{}, err
	}
	if m := s.productoAnticipo(ctx, empresa, cfg.ProductoAnticipo); m != "" {
		return pos.Resultado{}, contab.ValidationError{m}
	}
	var doc, cliDoc, cliNombre string
	if reserva != 0 {
		r, err := s.Reserva(ctx, empresa, reserva)
		if err != nil {
			return pos.Resultado{}, err
		}
		if r.Estado != Tentativa && r.Estado != Confirmada && r.Estado != EnCasa {
			return pos.Resultado{}, contab.ValidationError{"la reserva está " + strings.ToLower(NombreEstado[r.Estado])}
		}
		doc, cliDoc, cliNombre = r.Codigo(), r.ClienteDoc, r.ClienteNombre
	} else {
		e, err := s.Estadia(ctx, empresa, estadia)
		if err != nil {
			return pos.Resultado{}, err
		}
		if e.Estado != EnCasa {
			return pos.Resultado{}, contab.ValidationError{"la estadía ya está cerrada"}
		}
		doc, cliDoc, cliNombre = e.Codigo(), e.ClienteDoc, e.ClienteNombre
	}
	turno, err := s.turnoRecepcion(ctx, empresa)
	if err != nil {
		return pos.Resultado{}, err
	}
	r, err := s.pos.CobrarAdelanto(ctx, empresa, usuario, turno, pos.Adelanto{Documento: doc, ClienteDoc: cliDoc, ClienteNombre: cliNombre,
		Importe: importe, Pagos: pagos, Producto: cfg.ProductoAnticipo})
	if err != nil {
		return r, err
	}
	var res, est *int64
	if reserva != 0 {
		res = &reserva
	} else {
		est = &estadia
	}
	if _, err = s.pool.Exec(ctx, `INSERT INTO hot_adelantos (empresa_id, reserva_id, estadia_id, venta_id, importe, fecha, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7, 0))`, empresa, res, est, r.VentaID, importe, Hoy(), usuario); err != nil {
		return r, fmt.Errorf("el comprobante del adelanto se emitió, pero no quedó en %s: %w", doc, err)
	}
	return r, nil
}

// ---- check-out ----

// Folio is a folio of a stay with its charges not invoiced yet.
type Folio struct {
	Folio  string
	Cargos []Cargo
	Total  money.Amount
}

// PorFacturar lists the folios with charges still to invoice, A first.
func (e Estadia) PorFacturar() []Folio {
	var out []Folio
	for _, f := range []string{"A", "B"} {
		x := Folio{Folio: f}
		for _, c := range e.Cargos {
			if c.Folio == f && !c.Anulado && !c.Facturado() && c.OrdenID != 0 {
				x.Cargos = append(x.Cargos, c)
				x.Total += c.Importe
			}
		}
		if len(x.Cargos) > 0 {
			out = append(out, x)
		}
	}
	return out
}

// NochesPorCargar are the nights of a stay before a date with no charge yet
// (a night voided on purpose counts as charged): the check-out charges them
// when the day close has not.
func (e Estadia) NochesPorCargar(hasta time.Time) []time.Time {
	cargada := map[time.Time]bool{}
	for _, c := range e.Cargos {
		if c.Concepto == "noche" {
			cargada[c.Fecha] = true
		}
	}
	var out []time.Time
	for d := e.Llegada; d.Before(hasta); d = d.AddDate(0, 0, 1) {
		if !cargada[d] {
			out = append(out, d)
		}
	}
	return out
}

// FolioSalida is how a folio is invoiced at the check-out: to whom, what is
// paid now by each means (credit included) and whether the stay's deposits
// are applied to it.
type FolioSalida struct {
	Folio                                                     string
	ClienteDoc, ClienteNombre, ClienteDireccion, ClienteEmail string
	Pagos                                                     []pos.Pago
	Adelantos                                                 bool
	Exportacion                                               bool // lodging exported to the non-domiciled guest it is invoiced to

	hospedaje    *cpe.Hospedaje // the guest's data, once checked
	serieFactura string         // the till's, for an exported lodging
}

// Checkout is a check-out: one FolioSalida per folio to invoice.
type Checkout struct {
	Folios       []FolioSalida
	PuedeCredito bool // the cashier may leave a balance on the customer's credit line
}

// ResultadoSalida is what a check-out issued.
type ResultadoSalida struct {
	Comprobantes []pos.Resultado
	Cerrada      bool
	Aviso        string
}

// CheckOut ends a stay: it charges the nights still to charge, invoices each
// folio to its customer in one voucher (its sales orders exchanged together)
// charged at the reception till with the deposits applied, and closes the
// stay, leaving the room dirty. A folio that cannot be invoiced stops the
// check-out and leaves the stay open; the folios already invoiced stay so.
func (s *Service) CheckOut(ctx context.Context, empresa, usuario int, estadia int64, sal Checkout) (ResultadoSalida, error) {
	var out ResultadoSalida
	e, err := s.Estadia(ctx, empresa, estadia)
	if err != nil {
		return out, err
	}
	if e.Estado != EnCasa {
		return out, contab.ValidationError{"la estadía ya está cerrada"}
	}
	hoy := Hoy()
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return out, err
	}
	noches := e.NochesPorCargar(hoy)
	if len(noches) > 0 || len(e.PorFacturar()) > 0 {
		// check the till before charging anything
		if _, err := s.turnoRecepcion(ctx, empresa); err != nil {
			return out, err
		}
	}
	for _, d := range noches {
		if err := s.cargarNoche(ctx, empresa, usuario, cfg, e, d); err != nil {
			return out, err
		}
	}
	if e, err = s.Estadia(ctx, empresa, estadia); err != nil {
		return out, err
	}
	folios := e.PorFacturar()
	porFolio := map[string]FolioSalida{}
	for _, f := range sal.Folios {
		porFolio[f.Folio] = f
	}
	adelantos, err := s.AdelantosEstadia(ctx, empresa, e)
	if err != nil {
		return out, err
	}
	_, ventas := PorAplicar(adelantos)
	for _, f := range folios {
		if _, ok := porFolio[f.Folio]; !ok {
			return out, contab.ValidationError{"indique cómo se factura el folio " + f.Folio}
		}
	}
	// an exported folio and the deposits are checked before any voucher is issued
	for _, f := range folios {
		fs := porFolio[f.Folio]
		if fs.Exportacion {
			h, err := exportacion(e, f, fs, Hoy())
			if err != nil {
				return out, err
			}
			// SUNAT takes an exported lodging only in a factura
			if k, err := s.pos.Caja(ctx, empresa, cfg.CajaID); err != nil || k.SerieFactura == "" {
				return out, contab.ValidationError{"la exportación de hospedaje se emite en factura: indique la serie de facturas de la caja de la recepción"}
			} else {
				fs.serieFactura = k.SerieFactura
			}
			fs.hospedaje = h
			porFolio[f.Folio] = fs
		}
		if fs.Adelantos && len(ventas) > 0 {
			doc := strings.ToUpper(strings.TrimSpace(fs.ClienteDoc))
			tipo := cpe.Boleta
			if tipoDocCliente(doc) == "6" {
				tipo = cpe.Factura
			}
			if err := s.pos.ValidarAdelantos(ctx, empresa, tipo, primero(doc, "-"), "PEN", fs.Exportacion, ventas); err != nil {
				return out, err
			}
		}
	}
	var avisos []string
	for _, f := range folios {
		fs := porFolio[f.Folio]
		var aplicar []int64
		if fs.Adelantos && len(ventas) > 0 {
			aplicar, ventas = ventas, nil
		}
		r, err := s.facturarFolio(ctx, empresa, usuario, e, f, fs, aplicar, sal.PuedeCredito)
		if err != nil {
			var ve contab.ValidationError
			if errors.As(err, &ve) && len(folios) > 1 {
				return out, contab.ValidationError{"folio " + f.Folio + ": " + ve.Error()}
			}
			return out, err
		}
		out.Comprobantes = append(out.Comprobantes, r)
		if r.Aviso != "" {
			avisos = append(avisos, r.Aviso)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	// a till may have charged the room meanwhile: the stay stays open to
	// invoice it
	var nuevos bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hot_cargos c WHERE c.estadia_id = e.id AND NOT c.anulado
			AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes k JOIN cpe x ON x.id = k.cpe_id
				WHERE k.orden_id = c.orden_id AND x.estado NOT IN ('anulado', 'rechazado')))
		FROM hot_estadias e WHERE e.id=$1 FOR UPDATE`, e.ID).Scan(&nuevos); err != nil {
		return out, err
	}
	if nuevos {
		return out, contab.ValidationError{"llegó un cargo a la cuenta mientras se facturaba: haga de nuevo el check-out para facturarlo " +
			"(los comprobantes ya emitidos quedan)"}
	}
	if _, err := tx.Exec(ctx, `UPDATE hot_estadias SET estado='cerrada', checkout=now(), checkout_usuario_id=NULLIF($3, 0)
		WHERE id=$1 AND empresa_id=$2`, e.ID, empresa, usuario); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `UPDATE hot_habitaciones SET estado_limpieza='sucia', limpieza_cambio=now(), limpieza_usuario_id=NULLIF($2, 0)
		WHERE id=$1 AND estado_limpieza <> 'mantenimiento'`, e.HabitacionID, usuario); err != nil {
		return out, err
	}
	if e.ReservaID != 0 {
		// the booking has left once every room of it has checked in and out
		if _, err := tx.Exec(ctx, `UPDATE hot_reservas r SET estado='salida', modificado=now() WHERE r.id=$1
			AND NOT EXISTS (SELECT 1 FROM hot_estadias x WHERE x.reserva_id = r.id AND x.estado = 'en_casa')
			AND NOT EXISTS (SELECT 1 FROM hot_reserva_habitaciones l WHERE l.reserva_id = r.id
				AND NOT EXISTS (SELECT 1 FROM hot_estadias x WHERE x.reserva_id = r.id AND x.reserva_linea = l.linea))`, e.ReservaID); err != nil {
			return out, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	out.Cerrada = true
	if len(ventas) > 0 {
		var resto money.Amount
		for _, a := range adelantos {
			for _, v := range ventas {
				if a.VentaID == v {
					resto += a.Importe
				}
			}
		}
		avisos = append(avisos, fmt.Sprintf("Quedan S/ %s de adelantos sin aplicar.", resto.Display()))
	}
	out.Aviso = strings.Join(avisos, " ")
	return out, nil
}

// facturarFolio sets a folio's customer on its sales orders, exchanges them
// for one voucher and charges it at the reception till.
func (s *Service) facturarFolio(ctx context.Context, empresa, usuario int, e Estadia, f Folio, fs FolioSalida, adelantos []int64,
	puedeCredito bool) (pos.Resultado, error) {
	doc := strings.ToUpper(strings.TrimSpace(fs.ClienteDoc))
	nombre := strings.ToUpper(strings.TrimSpace(fs.ClienteNombre))
	direccion, correo := strings.TrimSpace(fs.ClienteDireccion), strings.TrimSpace(fs.ClienteEmail)
	tipo := tipoDocCliente(doc)
	if doc != "" && (nombre == "" || direccion == "" && tipo == "6") {
		// a registered customer, or SUNAT or RENIEC
		if n, d, c, _, err := s.pos.Cliente(ctx, empresa, doc); err == nil {
			nombre, direccion, correo = primero(nombre, strings.ToUpper(n)), primero(direccion, d), primero(correo, c)
		}
	}
	switch {
	case doc == "" && nombre == "":
		doc, nombre = "-", "CLIENTES VARIOS"
	case doc == "":
		doc = "-"
	case nombre == "":
		return pos.Resultado{}, contab.ValidationError{"indique el nombre del cliente"}
	}
	var ids []int64
	for _, c := range f.Cargos {
		o, err := s.fac.Orden(ctx, empresa, c.OrdenID)
		if err != nil {
			return pos.Resultado{}, err
		}
		ids = append(ids, o.ID)
		d := o.Datos
		if d.ClienteTipoDoc == tipo && d.ClienteDoc == doc && d.ClienteNombre == nombre && d.ClienteDireccion == direccion && d.ClienteEmail == correo {
			continue
		}
		d.ClienteTipoDoc, d.ClienteDoc, d.ClienteNombre, d.ClienteDireccion, d.ClienteEmail = tipo, doc, nombre, direccion, correo
		if _, err := s.fac.GuardarOrden(ctx, empresa, usuario, o.ID, d, o.Lista); err != nil {
			return pos.Resultado{}, err
		}
	}
	turno, err := s.turnoRecepcion(ctx, empresa)
	if err != nil {
		return pos.Resultado{}, err
	}
	cid, err := s.fac.Canjear(ctx, empresa, usuario, ids, Hoy().Format("2006-01-02"))
	if err != nil {
		return pos.Resultado{}, err
	}
	if fs.hospedaje != nil {
		if err := s.exportar(ctx, empresa, usuario, cid, fs.hospedaje, fs.serieFactura); err != nil {
			s.fac.Eliminar(ctx, empresa, cid)
			return pos.Resultado{}, err
		}
	}
	r, err := s.pos.Facturar(ctx, empresa, usuario, turno, pos.Cobranza{CpeID: cid, Pagos: fs.Pagos, Adelantos: adelantos, PuedeCredito: puedeCredito})
	if err != nil {
		// the orders are left to invoice again
		s.fac.Eliminar(ctx, empresa, cid)
		return r, err
	}
	return r, nil
}

// ---- exportación a no domiciliados ----

// DiasExportacion is the longest stay whose lodging is an export: the IGV
// law counts it per entry into the country.
const DiasExportacion = 60

// exportacion checks that a folio can be invoiced as lodging exported to a
// non-domiciled guest and gives the guest's data for the voucher: only
// nights, to a guest of the stay with a passport or another foreign
// document, residing abroad, with the date of entry into the country and a
// stay of at most 60 days.
func exportacion(e Estadia, f Folio, fs FolioSalida, hoy time.Time) (*cpe.Hospedaje, error) {
	for _, c := range f.Cargos {
		if c.Concepto != "noche" && c.Concepto != "alimentacion" {
			return nil, contab.ValidationError{"el folio " + f.Folio + " lleva consumos o servicios: páselos al otro folio para exportar solo el alojamiento y su alimentación"}
		}
	}
	doc := strings.ToUpper(strings.TrimSpace(fs.ClienteDoc))
	var h *Huesped
	for i := range e.Huespedes {
		if strings.EqualFold(e.Huespedes[i].NumeroDoc, doc) {
			h = &e.Huespedes[i]
		}
	}
	if h == nil || doc == "" {
		return nil, contab.ValidationError{"la exportación de hospedaje se factura al huésped no domiciliado: indique el documento de un huésped de la estadía"}
	}
	emisor := CodigoPais(h.Nacionalidad)
	if emisor == "" {
		return nil, contab.ValidationError{"registre la nacionalidad del huésped " + h.Nombre() + " como el país que emitió su pasaporte (por ejemplo, ESTADOS UNIDOS)"}
	}
	if h.TipoDoc != "7" && h.TipoDoc != "0" {
		return nil, contab.ValidationError{"la exportación de hospedaje es para un huésped con pasaporte u otro documento extranjero, no con " + nombreDoc[h.TipoDoc]}
	}
	pais := CodigoPais(h.PaisResidencia)
	switch {
	case strings.TrimSpace(h.PaisResidencia) == "":
		return nil, contab.ValidationError{"registre el país de residencia del huésped " + h.Nombre() + " (en la estadía, Huéspedes)"}
	case pais == "":
		return nil, contab.ValidationError{"no se reconoce el país de residencia «" + h.PaisResidencia + "»: corríjalo con el nombre de un país"}
	case pais == "PE":
		return nil, contab.ValidationError{"el huésped " + h.Nombre() + " reside en el Perú: no es una exportación"}
	case h.IngresoPais == nil:
		return nil, contab.ValidationError{"registre la fecha de ingreso al país del huésped " + h.Nombre() + " (la de su control migratorio)"}
	}
	dias := int(hoy.Sub(e.Llegada).Hours() / 24)
	if dias < 1 {
		dias = 1
	}
	if dias > DiasExportacion || e.Llegada.Sub(*h.IngresoPais) > 0 && int(hoy.Sub(*h.IngresoPais).Hours()/24) > DiasExportacion {
		return nil, contab.ValidationError{fmt.Sprintf("el huésped lleva más de %d días en el país: el hospedaje ya no es una exportación", DiasExportacion)}
	}
	return &cpe.Hospedaje{DocTipo: h.TipoDoc, DocNumero: h.NumeroDoc, Nombre: strings.ToUpper(h.Apellidos + ", " + h.Nombres),
		PaisResidencia: pais, PaisPasaporte: emisor, IngresoPais: h.IngresoPais.Format("2006-01-02"), Ingreso: e.Llegada.Format("2006-01-02"),
		Salida: hoy.Format("2006-01-02"), Dias: dias}, nil
}

// exportar turns the draft of a folio into lodging exported to a
// non-domiciled guest: a factura of the till's series, operation 0202,
// every line without IGV (export) and the guest's data.
func (s *Service) exportar(ctx context.Context, empresa, usuario int, cid int64, h *cpe.Hospedaje, serie string) error {
	d, err := s.fac.Documento(ctx, empresa, cid)
	if err != nil {
		return err
	}
	v := d.Datos
	v.Operacion, v.Hospedaje, v.ClienteTipoDoc, v.Tipo, v.Serie = cpe.OperacionHospedaje, h, h.DocTipo, cpe.Factura, serie
	for i := range v.Items {
		v.Items[i].TipoIGV = cpe.IGVExportacion
	}
	if err := cpe.Calcular(&v); err != nil {
		return err
	}
	_, err = s.fac.Guardar(ctx, empresa, usuario, cid, v)
	return err
}

// MoverCargo passes a charge not invoiced yet of a stay in house to the
// other folio (A to B, B to A).
func (s *Service) MoverCargo(ctx context.Context, empresa int, cargo int64) (string, error) {
	var folio string
	err := s.pool.QueryRow(ctx, `UPDATE hot_cargos c SET folio = CASE c.folio WHEN 'A' THEN 'B' ELSE 'A' END
		FROM hot_estadias e WHERE c.id=$1 AND c.empresa_id=$2 AND e.id = c.estadia_id AND e.estado = 'en_casa' AND NOT c.anulado
			AND NOT EXISTS (SELECT 1 FROM ordenes_venta_canjes k JOIN cpe x ON x.id = k.cpe_id
				WHERE k.orden_id = c.orden_id AND x.estado NOT IN ('anulado', 'rechazado'))
		RETURNING c.folio`, cargo, empresa).Scan(&folio)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", contab.ValidationError{"solo se cambia de folio un cargo sin facturar ni anular de una estadía en casa"}
	}
	return folio, err
}
