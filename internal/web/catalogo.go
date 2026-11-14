package web

import (
	"fmt"
	"net/http"
	"strings"

	"contabb/internal/contab"
	"contabb/internal/facturacion"
	"contabb/internal/localization/pe/cpe"
)

// ---- catálogo de productos y servicios ----

func (s *Server) productos(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	q := r.URL.Query()
	f := facturacion.FiltroProductos{Texto: q.Get("q"), Categoria: q.Get("categoria"), Tipo: q.Get("tipo")}
	list, err := s.fac.Catalogo(r.Context(), se.EmpresaID, f)
	if err != nil {
		s.serverError(w, err)
		return
	}
	cats, err := s.fac.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "productos", page{Title: "Productos y servicios", S: se, Active: "productos", Data: map[string]any{
		"Lista": list, "F": f, "Categorias": cats, "Inventario": s.fac.InventarioActivo(r.Context(), se.EmpresaID)}})
}

// productoForm shows a new item or one to change.
func (s *Server) productoForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	p := facturacion.Producto{Tipo: "B", Unidad: "NIU", Moneda: "PEN", TipoIGV: 1, Activo: true}
	if c := r.PathValue("codigo"); c != "" {
		var err error
		if p, err = s.fac.Producto(r.Context(), sess(r).EmpresaID, c); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	s.renderProductoForm(w, r, p, p.Codigo != "", nil)
}

func (s *Server) renderProductoForm(w http.ResponseWriter, r *http.Request, p facturacion.Producto, existe bool, errs []string) {
	se := sess(r)
	cats, err := s.fac.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	areas, _ := s.pos.Areas(r.Context(), se.EmpresaID, true)
	almacenes, _ := s.inv.Almacenes(r.Context(), se.EmpresaID, true)
	s.render(w, r, "producto_form", page{Title: "Producto o servicio", S: se, Active: "productos", Errors: errs, Data: map[string]any{
		"P": p, "Existe": existe, "Categorias": cats, "TiposIGV": cpe.TiposIGV, "TiposExistencia": facturacion.TiposExistencia,
		"Inventario": s.fac.InventarioActivo(r.Context(), se.EmpresaID), "Areas": areas, "Almacenes": almacenes}})
}

func (s *Server) productoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	p := facturacion.Producto{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"), Tipo: r.FormValue("tipo"),
		Unidad: r.FormValue("unidad"), CodigoSunat: strings.TrimSpace(r.FormValue("codigo_sunat")),
		ValorUnitario: strings.TrimSpace(r.FormValue("valor_unitario")), ValorCompra: strings.TrimSpace(r.FormValue("valor_compra")),
		Moneda: r.FormValue("moneda"), TipoIGV: atoi(r.FormValue("tipo_igv"), 1), CuentaVentas: r.FormValue("cuenta_ventas"),
		CuentaCompras: r.FormValue("cuenta_compras"), Categoria: r.FormValue("categoria"), Marca: r.FormValue("marca"),
		TipoExistencia: r.FormValue("tipo_existencia"), Detraccion: strings.TrimSpace(r.FormValue("detraccion")),
		Inventariable: r.FormValue("inventariable") == "on", Activo: r.FormValue("activo") == "on",
		StockMinimo: r.FormValue("stock_minimo"), Lotes: r.FormValue("lotes") == "on",
		Series: r.FormValue("series") == "on", Area: r.FormValue("area"), AlmacenVenta: r.FormValue("almacen_venta"),
		CodigoBarras: r.FormValue("codigo_barras"), TasaGeneral: r.FormValue("tasa_general") == "on"}
	if err := s.fac.GuardarProducto(r.Context(), sess(r).EmpresaID, p); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderProductoForm(w, r, p, r.FormValue("existe") == "1", strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Producto "+strings.ToUpper(strings.TrimSpace(p.Codigo))+" guardado.")
	http.Redirect(w, r, "/productos", http.StatusSeeOther)
}

// apiProductos lists the active items for an order or voucher, priced
// with the price list given as ?lista=.
func (s *Server) apiProductos(w http.ResponseWriter, r *http.Request) {
	list, err := s.fac.ProductosParaVender(r.Context(), sess(r).EmpresaID, r.URL.Query().Get("q"), r.URL.Query().Get("lista"))
	if err != nil {
		s.serverError(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) productosCSV(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	b, err := s.fac.CatalogoCSV(r.Context(), sess(r).EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	descargar(w, "text/csv; charset=utf-8", "productos.csv", b)
}

func (s *Server) productosPlantilla(w http.ResponseWriter, r *http.Request) {
	descargar(w, "text/csv; charset=utf-8", "plantilla_productos.csv", facturacion.PlantillaProductos())
}

func (s *Server) productosImportarForm(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	s.renderImportarProductos(w, r, nil)
}

func (s *Server) renderImportarProductos(w http.ResponseWriter, r *http.Request, errs []string) {
	se := sess(r)
	cats, err := s.fac.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "productos_importar", page{Title: "Importar productos", S: se, Active: "productos", Errors: errs, Data: map[string]any{
		"Categorias": cats, "TiposIGV": cpe.TiposIGV, "TiposExistencia": facturacion.TiposExistencia,
		"Inventario": s.fac.InventarioActivo(r.Context(), se.EmpresaID)}})
}

func (s *Server) productosImportar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	filas, err := archivoSubido(w, r)
	var n int
	var malas []contab.ErrorFila
	if err == nil {
		n, malas, err = s.fac.ImportarProductos(r.Context(), sess(r).EmpresaID, filas)
	}
	if msg, ok := msgError(err); ok {
		s.renderImportarProductos(w, r, strings.Split(msg, "; "))
		return
	} else if err != nil {
		s.serverError(w, err)
		return
	}
	if len(malas) > 0 {
		s.renderImportarProductos(w, r, append([]string{"No se importó ningún producto. Corrija estas filas y vuelva a subir el archivo:"},
			erroresFilas(malas)...))
		return
	}
	setFlash(w, fmt.Sprintf("%d productos importados (nuevos o actualizados).", n))
	http.Redirect(w, r, "/productos", http.StatusSeeOther)
}

// ---- categorías ----

func (s *Server) categoriasProducto(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	s.renderCategoriasProducto(w, r, facturacion.Categoria{Activo: true}, nil)
}

func (s *Server) renderCategoriasProducto(w http.ResponseWriter, r *http.Request, edit facturacion.Categoria, errs []string) {
	se := sess(r)
	list, err := s.fac.Categorias(r.Context(), se.EmpresaID)
	if err != nil {
		s.serverError(w, err)
		return
	}
	if c := r.URL.Query().Get("codigo"); c != "" && r.Method == http.MethodGet {
		for _, x := range list {
			if x.Codigo == c {
				edit = x
			}
		}
	}
	s.render(w, r, "productos_categorias", page{Title: "Categorías de productos", S: se, Active: "productos", Errors: errs,
		Data: map[string]any{"Lista": list, "C": edit, "Inventario": s.fac.InventarioActivo(r.Context(), se.EmpresaID), "Areas": areasPOS(s, r)}})
}

func (s *Server) categoriaProductoGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	c := facturacion.Categoria{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"), CuentaVentas: r.FormValue("cuenta_ventas"),
		CuentaCompras: r.FormValue("cuenta_compras"), CuentaExistencias: r.FormValue("cuenta_existencias"),
		CuentaVariacion: r.FormValue("cuenta_variacion"), CuentaCosto: r.FormValue("cuenta_costo"), Activo: r.FormValue("activo") == "on",
		Area: r.FormValue("area")}
	if err := s.fac.GuardarCategoria(r.Context(), sess(r).EmpresaID, c); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderCategoriasProducto(w, r, c, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Categoría "+strings.ToUpper(strings.TrimSpace(c.Codigo))+" guardada.")
	http.Redirect(w, r, "/productos/categorias", http.StatusSeeOther)
}

func (s *Server) categoriaProductoEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	msg := "Categoría eliminada."
	if err := s.fac.EliminarCategoria(r.Context(), sess(r).EmpresaID, r.PathValue("codigo")); err != nil {
		m, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		msg = m
	}
	setFlash(w, msg)
	http.Redirect(w, r, "/productos/categorias", http.StatusSeeOther)
}

// ---- listas de precios ----

func (s *Server) listasPrecios(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	se := sess(r)
	list, err := s.fac.ListasPrecios(r.Context(), se.EmpresaID, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "productos_listas", page{Title: "Listas de precios", S: se, Active: "productos", Data: map[string]any{"Lista": list}})
}

func (s *Server) listaPreciosGuardar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	l := facturacion.ListaPrecios{Codigo: r.FormValue("codigo"), Descripcion: r.FormValue("descripcion"), Moneda: r.FormValue("moneda"),
		Activo: r.FormValue("activo") == "on"}
	codigo := strings.ToUpper(strings.TrimSpace(l.Codigo))
	if err := s.fac.GuardarListaPrecios(r.Context(), sess(r).EmpresaID, l); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		setFlash(w, msg)
		http.Redirect(w, r, "/productos/listas", http.StatusSeeOther)
		return
	}
	setFlash(w, "Lista de precios "+codigo+" guardada.")
	http.Redirect(w, r, "/productos/listas/"+codigo, http.StatusSeeOther)
}

func (s *Server) listaPrecios(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	s.renderListaPrecios(w, r, nil)
}

func (s *Server) renderListaPrecios(w http.ResponseWriter, r *http.Request, errs []string) {
	se := sess(r)
	codigo := r.PathValue("codigo")
	listas, err := s.fac.ListasPrecios(r.Context(), se.EmpresaID, false)
	if err != nil {
		s.serverError(w, err)
		return
	}
	var lista *facturacion.ListaPrecios
	for i := range listas {
		if listas[i].Codigo == codigo {
			lista = &listas[i]
		}
	}
	if lista == nil {
		http.NotFound(w, r)
		return
	}
	precios, err := s.fac.PreciosDeLista(r.Context(), se.EmpresaID, codigo)
	if err != nil {
		s.serverError(w, err)
		return
	}
	s.render(w, r, "productos_lista", page{Title: "Lista de precios", S: se, Active: "productos", Errors: errs,
		Data: map[string]any{"L": lista, "Precios": precios}})
}

func (s *Server) listaPreciosValores(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	codigo := r.PathValue("codigo")
	valores := map[string]string{}
	prods, vals := r.Form["producto"], r.Form["valor"]
	for i := range prods {
		if i < len(vals) {
			valores[prods[i]] = vals[i]
		}
	}
	if err := s.fac.GuardarPrecios(r.Context(), sess(r).EmpresaID, codigo, valores); err != nil {
		msg, ok := msgError(err)
		if !ok {
			s.serverError(w, err)
			return
		}
		s.renderListaPrecios(w, r, strings.Split(msg, "; "))
		return
	}
	setFlash(w, "Precios guardados.")
	http.Redirect(w, r, "/productos/listas/"+codigo, http.StatusSeeOther)
}

func (s *Server) listaPreciosEliminar(w http.ResponseWriter, r *http.Request) {
	if !soloPeru(w, r) {
		return
	}
	if err := s.fac.EliminarListaPrecios(r.Context(), sess(r).EmpresaID, r.PathValue("codigo")); err != nil {
		s.serverError(w, err)
		return
	}
	setFlash(w, "Lista de precios eliminada.")
	http.Redirect(w, r, "/productos/listas", http.StatusSeeOther)
}
