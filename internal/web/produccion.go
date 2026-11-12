package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"contabb/internal/produccion"
)

// ---- producción ----

// idForm reads an id posted in a form field.
func idForm(r *http.Request, campo string) int64 {
	id, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue(campo)), 10, 64)
	return id
}

// filasInsumos is how many empty material rows the recipe form adds.
const filasInsumos = 4

func (s *Server) prodOrdenes(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.prod.Ordenes(r.Context(), se.EmpresaID, se.Anio, se.Mes)
	if err != nil {
		s.serverError(w, err)
		return
	}
	recetas, _ := s.prod.Recetas(r.Context(), se.EmpresaID, true)
	almacenes, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	s.render(w, r, "prod_ordenes", page{Title: "Órdenes de producción", S: se, Active: "prod-ordenes", Data: map[string]any{
		"Lista": list, "Recetas": recetas, "Almacenes": almacenes, "Hoy": hoy(), "Activo": s.inv.Activo(r.Context(), se.EmpresaID)}})
}

func (s *Server) prodOrdenCrear(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	o := produccion.Orden{Fecha: fechaDe(r, "fecha"), Cantidad: r.FormValue("cantidad"), AlmacenInsumos: r.FormValue("almacen_insumos"),
		AlmacenProducto: r.FormValue("almacen_producto"), Observaciones: r.FormValue("observaciones")}
	o.RecetaID = idForm(r, "receta")
	id, err := s.prod.NuevaOrden(r.Context(), se.EmpresaID, se.UsuarioID, o)
	if err != nil {
		if s.flashError(w, err) {
			return
		}
		http.Redirect(w, r, "/produccion", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/produccion/ordenes/%d", id), http.StatusSeeOther)
}

func (s *Server) prodOrden(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	o, err := s.prod.Orden(r.Context(), se.EmpresaID, idDe(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "prod_orden", page{Title: o.Codigo(), S: se, Active: "prod-ordenes", Data: map[string]any{"O": o, "Hoy": hoy()}})
}

func (s *Server) prodOrdenAccion(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	id := idDe(r, "id")
	ctx := r.Context()
	var err error
	msg := ""
	switch r.PathValue("accion") {
	case "terminar":
		r.ParseForm()
		err = s.prod.Terminar(ctx, se.EmpresaID, se.UsuarioID, id, produccion.Cierre{Fecha: fechaDe(r, "fecha"), Producida: r.FormValue("producida"),
			Reales: r.Form["real"], Lote: r.FormValue("lote"), Vencimiento: fechaDe(r, "vencimiento")})
		msg = "Orden terminada: los materiales salieron del almacén y el producto ingresó a su costo."
	case "recalcular":
		dif, e := s.prod.Recalcular(ctx, se.EmpresaID, id)
		err = e
		msg = "Costo recalculado."
		if dif != 0 {
			msg = fmt.Sprintf("Costo recalculado: los materiales cambiaron en %s.", dif.Display())
		}
	case "anular":
		err = s.prod.Anular(ctx, se.EmpresaID, id)
		msg = "Orden anulada."
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		if s.flashError(w, err) {
			return
		}
	} else {
		setFlash(w, msg)
	}
	http.Redirect(w, r, fmt.Sprintf("/produccion/ordenes/%d", id), http.StatusSeeOther)
}

func (s *Server) prodRecetas(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.prod.Recetas(r.Context(), se.EmpresaID, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "prod_recetas", page{Title: "Recetas", S: se, Active: "prod-recetas", Data: map[string]any{"Lista": list}})
}

// prodReceta shows a recipe with its standard cost, or a new one.
func (s *Server) prodReceta(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	x := produccion.Receta{Cantidad: "1", Activo: true}
	if id := idDe(r, "id"); id != 0 {
		var err error
		if x, err = s.prod.Receta(r.Context(), se.EmpresaID, id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s.renderReceta(w, r, x, nil)
}

func (s *Server) renderReceta(w http.ResponseWriter, r *http.Request, x produccion.Receta, errs []string) {
	se := sess(r)
	var costo *produccion.Costo
	if x.ID != 0 && len(errs) == 0 {
		if c, err := s.prod.CostoEstandar(r.Context(), se.EmpresaID, &x); err == nil {
			costo = &c
		}
	}
	for i := 0; i < filasInsumos; i++ {
		x.Insumos = append(x.Insumos, produccion.Insumo{})
	}
	titulo := "Nueva receta"
	if x.ID != 0 {
		titulo = "Receta de " + x.Producto
	}
	s.render(w, r, "prod_receta", page{Title: titulo, S: se, Active: "prod-recetas", Errors: errs, Data: map[string]any{"R": x, "Costo": costo}})
}

func (s *Server) prodRecetaGuardar(w http.ResponseWriter, r *http.Request) {
	se := sess(r)
	r.ParseForm()
	x := produccion.Receta{ID: idForm(r, "id"), Producto: r.FormValue("producto"), Nombre: r.FormValue("nombre"), Cantidad: r.FormValue("cantidad"),
		ManoObra: parseMonto(r.FormValue("mano_obra")), Indirectos: parseMonto(r.FormValue("indirectos")), Activo: r.FormValue("activo") == "on",
		Notas: r.FormValue("notas")}
	for i := range r.Form["insumo"] {
		x.Insumos = append(x.Insumos, produccion.Insumo{Producto: formCol(r, "insumo", i), Cantidad: formCol(r, "insumo_cantidad", i),
			Merma: formCol(r, "merma", i)})
	}
	id, err := s.prod.GuardarReceta(r.Context(), se.EmpresaID, x)
	if err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		var llenos []produccion.Insumo
		for _, i := range x.Insumos {
			if strings.TrimSpace(i.Producto) != "" || strings.TrimSpace(i.Cantidad) != "" {
				llenos = append(llenos, i)
			}
		}
		x.Insumos = llenos
		s.renderReceta(w, r, x, strings.Split(m, "; "))
		return
	}
	setFlash(w, "Receta guardada.")
	http.Redirect(w, r, fmt.Sprintf("/produccion/recetas/%d", id), http.StatusSeeOther)
}
