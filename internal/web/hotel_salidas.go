package web

import (
	"fmt"
	"net/http"
	"strings"

	"contabb/internal/hotel"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"
	"contabb/internal/pos"
)

// ---- hotel: adelantos y check-out ----

// pagosForm reads what is paid by each means from a form: the field of each
// means is <prefijo><medio>, with its reference in <prefijo>ref_<medio>.
// Credit is read only for a cashier allowed to leave it.
func pagosForm(r *http.Request, prefijo string, credito bool) []pos.Pago {
	var pagos []pos.Pago
	for _, m := range pos.Medios {
		p := pos.Pago{Medio: m, Importe: parseMonto(r.FormValue(prefijo + m)), Referencia: r.FormValue(prefijo + "ref_" + m)}
		if m == "efectivo_usd" {
			p.VueltoMoneda = r.FormValue(prefijo + "vuelto_moneda")
		}
		pagos = append(pagos, p)
	}
	if credito {
		pagos = append(pagos, pos.Pago{Medio: pos.MedioCredito, Importe: parseMonto(r.FormValue(prefijo + pos.MedioCredito))})
	}
	return pagos
}

// pagoAdelanto is the deposit of a form: its currency ("": the booking's),
// its amount in it, paid by one means, with what was handed in the means'
// currency (empty: what covers it at the commercial rate, dollars at the
// buying rate and soles at the selling one) and the currency of the change.
func (s *Server) pagoAdelanto(r *http.Request) (string, money.Amount, []pos.Pago) {
	moneda := r.FormValue("moneda")
	importe := parseMonto(r.FormValue("importe"))
	p := pos.Pago{Medio: r.FormValue("medio"), Importe: importe, Referencia: r.FormValue("referencia"), VueltoMoneda: r.FormValue("vuelto_moneda")}
	medioUSD := pos.MonedaMedio[p.Medio] == "USD"
	if entregado := parseMonto(r.FormValue("entregado")); entregado > 0 {
		p.Importe = entregado
	} else if medioUSD != (moneda == "USD") {
		if tc, err := s.fac.TipoCambioComercial(r.Context(), sess(r).EmpresaID, hoy()); err == nil {
			// rounded up to the cent
			if medioUSD {
				p.Importe = (importe*1_000_000 + money.Amount(tc.Compra) - 1) / money.Amount(tc.Compra)
			} else {
				p.Importe = (importe*money.Amount(tc.Venta) + 999_999) / 1_000_000
			}
		}
	}
	return moneda, importe, []pos.Pago{p}
}

// folioVista is a folio on the check-out form: what it adds up, how it is
// to be invoiced and the amounts typed by means.
type folioVista struct {
	F             hotel.Folio
	In            hotel.FolioSalida
	Noches        int          // nights still to charge, in folio A
	ImporteNoches money.Amount // what they add up, in soles
	Saldo         money.Amount // what is left after the deposits, if applied here
	// in dollars, about (each charge is converted on the voucher): the
	// total and what is left
	TotalUSD, SaldoUSD money.Amount
	Montos             map[string]string
}

// hotSalida is the check-out form of a stay: its folios to invoice, folio A
// to who pays the stay and folio B to the main guest.
func (s *Server) hotSalida(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	e, err := s.hot.Estadia(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if e.Estado != hotel.EnCasa {
		http.Redirect(w, r, fmt.Sprintf("/hotel/estadias/%d", e.ID), http.StatusSeeOther)
		return
	}
	cliente := hotel.FolioSalida{Folio: "A", ClienteDoc: e.ClienteDoc, ClienteNombre: e.ClienteNombre, Adelantos: true, Moneda: e.Moneda}
	if cliente.ClienteDoc == "-" {
		cliente.ClienteDoc = ""
	}
	t := e.Titular()
	huesped := hotel.FolioSalida{Folio: "B", ClienteDoc: t.NumeroDoc, ClienteNombre: t.Nombre(), ClienteEmail: t.Correo, Moneda: e.Moneda}
	s.renderSalida(w, r, e, []hotel.FolioSalida{cliente, huesped}, nil)
}

func (s *Server) renderSalida(w http.ResponseWriter, r *http.Request, e hotel.Estadia, entradas []hotel.FolioSalida, errs []string) {
	se := sess(r)
	ctx := r.Context()
	folios := e.PorFacturar()
	noches := e.NochesPorCargar(hotel.Hoy())
	if len(noches) > 0 && (len(folios) == 0 || folios[0].Folio != "A") {
		folios = append([]hotel.Folio{{Folio: "A"}}, folios...)
	}
	adelantos, _ := s.hot.AdelantosEstadia(ctx, se.EmpresaID, e)
	tc, errTC := s.fac.TipoCambioComercial(ctx, se.EmpresaID, hoy())
	porAplicar, _ := hotel.PorAplicar(adelantos)
	var vista []folioVista
	for _, f := range folios {
		v := folioVista{F: f, In: hotel.FolioSalida{Folio: f.Folio, Moneda: e.Moneda}, Montos: map[string]string{}}
		for _, in := range entradas {
			if in.Folio == f.Folio {
				v.In = in
			}
		}
		if errTC == nil {
			for _, c := range f.Cargos {
				if c.MonedaOrigen == "USD" && c.ImporteOrigen > 0 {
					v.TotalUSD += c.ImporteOrigen
				} else {
					v.TotalUSD += tc.ADolares(c.Importe)
				}
			}
		}
		if f.Folio == "A" {
			// the nights at the stay's price, in its booking's currency
			precio := e.Precio * money.Amount(len(noches))
			v.Noches, v.ImporteNoches = len(noches), precio
			if e.Moneda == "USD" {
				v.TotalUSD += precio
				if errTC == nil {
					v.ImporteNoches = tc.ASoles(precio)
				}
			} else if errTC == nil {
				v.TotalUSD += tc.ADolares(precio)
			}
			v.F.Total += v.ImporteNoches
		}
		v.Saldo, v.SaldoUSD = v.F.Total, v.TotalUSD
		if v.In.Adelantos {
			// the deposits in the other currency pay at the commercial rate
			v.Saldo = max(v.F.Total-porAplicar["PEN"], 0)
			v.SaldoUSD = max(v.TotalUSD-porAplicar["USD"], 0)
			if errTC == nil {
				v.Saldo = max(v.Saldo-tc.ValorDolares(porAplicar["USD"]), 0)
				v.SaldoUSD = max(v.SaldoUSD-porAplicar["PEN"].Div(tc.Venta), 0)
			}
		}
		for _, p := range v.In.Pagos {
			if p.Importe != 0 {
				v.Montos[p.Medio] = p.Importe.String()
			}
		}
		vista = append(vista, v)
	}
	s.render(w, r, "hot_salida", page{Title: "Check-out " + e.Codigo(), S: se, Active: "hot-recepcion", Errors: errs, Data: map[string]any{
		"E": e, "Folios": vista, "Adelantos": adelantos, "PorAplicar": porAplicar, "Medios": pos.Medios, "NombreMedio": pos.NombreMedio, "TC": tc,
		"ConTC":   errTC == nil,
		"Credito": se.Puede("pos_credito"), "MedioCredito": pos.MedioCredito}})
}

// hotSalidaGuardar checks a stay out: each folio invoiced and charged at the
// reception till.
func (s *Server) hotSalidaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	ctx := r.Context()
	r.ParseForm()
	e, err := s.hot.Estadia(ctx, se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	k := hotel.Checkout{PuedeCredito: se.Puede("pos_credito")}
	for _, f := range []string{"A", "B"} {
		if r.FormValue(f+"_folio") == "" {
			continue
		}
		k.Folios = append(k.Folios, hotel.FolioSalida{Folio: f, ClienteDoc: r.FormValue(f + "_doc"), ClienteNombre: r.FormValue(f + "_nombre"),
			ClienteDireccion: r.FormValue(f + "_direccion"), ClienteEmail: r.FormValue(f + "_correo"), Adelantos: r.FormValue("adelantos") == f,
			Exportacion: r.FormValue(f+"_exportacion") == "on", Moneda: r.FormValue(f + "_moneda"), Pagos: pagosForm(r, f+"_", k.PuedeCredito)})
	}
	out, err := s.hot.CheckOut(ctx, se.EmpresaID, se.UsuarioID, e.ID, k)
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		e, _ = s.hot.Estadia(ctx, se.EmpresaID, e.ID)
		s.renderSalida(w, r, e, k.Folios, strings.Split(m, "; "))
		return
	}
	var docs, vueltos []string
	for _, c := range out.Comprobantes {
		if d, err := s.fac.Documento(ctx, se.EmpresaID, c.CpeID); err == nil && d.Datos.Numero != 0 {
			docs = append(docs, fmt.Sprintf("%s-%d", d.Datos.Serie, d.Datos.Numero))
		} else if err == nil {
			docs = append(docs, d.Datos.Serie+" (borrador)")
		}
		if c.Vuelto > 0 {
			vueltos = append(vueltos, vueltoTexto(c))
		}
	}
	msg := "Check-out registrado."
	if len(docs) > 0 {
		msg = "Check-out registrado: " + strings.Join(docs, ", ") + "."
	}
	if len(vueltos) > 0 {
		msg += " Vuelto: " + strings.Join(vueltos, "; ") + "."
	}
	setFlash(w, strings.TrimSpace(msg+" "+out.Aviso))
	http.Redirect(w, r, fmt.Sprintf("/hotel/estadias/%d", e.ID), http.StatusSeeOther)
}

// mensajeAdelanto tells the voucher a deposit was issued with.
func (s *Server) mensajeAdelanto(r *http.Request, res pos.Resultado) string {
	msg := "Adelanto cobrado en la caja de la recepción."
	if d, err := s.fac.Documento(r.Context(), sess(r).EmpresaID, res.CpeID); err == nil && res.CpeID != 0 {
		numero := d.Datos.Serie
		if d.Datos.Numero != 0 {
			numero = fmt.Sprintf("%s-%d", d.Datos.Serie, d.Datos.Numero)
		}
		msg = fmt.Sprintf("Adelanto cobrado con la %s %s.", strings.ToLower(cpe.NombreTipo[d.Datos.Tipo]), numero)
	}
	return strings.TrimSpace(msg + " " + res.Aviso)
}
