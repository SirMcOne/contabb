package activos

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/money"
)

// FilaMatriz is a unit of the real-estate matrix, or a subtotal: areas of
// the period, cost and accumulated depreciation of its components in the
// chosen book.
type FilaMatriz struct {
	Unidad      Unidad
	Titulo      string // subtotals and total: what they add up
	Nivel       int    // 0 unit, 1 section, 2 floor, 3 property
	Ampliacion  money.Rate
	AreaVentas  money.Rate // area sold or retired in the period
	SaldoArea   money.Rate
	Costo       Libro
	Dep         Libro
	Componentes int
}

// Neto is the closing carrying amount.
func (f FilaMatriz) Neto() money.Precise { return f.Costo.Final() - f.Dep.Final() }

// Adiciones are acquisitions and transfers in or out, net.
func (f FilaMatriz) Adiciones() money.Precise { return f.Costo.Cargos + f.Costo.Transferencias }

// DepAjustes is the depreciation carried by transfers, net.
func (f FilaMatriz) DepAjustes() money.Precise { return f.Dep.Transferencias }

func (f *FilaMatriz) sumar(o FilaMatriz) {
	f.Ampliacion += o.Ampliacion
	f.AreaVentas += o.AreaVentas
	f.SaldoArea += o.SaldoArea
	f.Costo.sumar(o.Costo)
	f.Dep.sumar(o.Dep)
	f.Componentes += o.Componentes
}

// Matriz is the property report by floor and section.
type Matriz struct {
	Inmueble Inmueble
	Anio     int
	Desde    int
	Hasta    int
	Libro    string // "niif" or "tributario"
	// Consolidado: all the companies that hold a share in the property
	Consolidado bool
	Filas       []FilaMatriz
	Total       FilaMatriz
	// Cuadra: the rows add up to the subtotals and the total, vertically,
	// and every row closes horizontally (initial + additions - retirements
	// = final); Descuadres says where not
	Cuadra     bool
	Descuadres []string
}

var nombresSeccion = map[string]string{Exclusiva: "Secciones de propiedad exclusiva", Comun: "Bienes y servicios comunes",
	Reservada: "Zonas reservadas y aires"}

// MatrizInmobiliaria builds the matrix of a property for months desde to
// hasta of anio: every unit (sold ones too, while they moved in the
// period), grouped by floor and then exclusive, common and reserved
// sections, with subtotals.
//
// consolidado adds up every company of the licence that holds a share in
// the property: the whole building; otherwise only the company's part.
func (s *Service) MatrizInmobiliaria(ctx context.Context, empresa, inmueble, anio, desde, hasta int, libro string, etiqueta int,
	consolidado bool) (Matriz, error) {
	inm, err := s.Inmueble(ctx, empresa, inmueble)
	if err != nil {
		return Matriz{}, err
	}
	if libro != "tributario" {
		libro = "niif"
	}
	m := Matriz{Inmueble: inm, Anio: anio, Desde: desde, Hasta: hasta, Libro: libro, Consolidado: consolidado}
	empresas := []int{empresa}
	if consolidado {
		if empresas, err = s.EmpresasDelInmueble(ctx, inmueble); err != nil {
			return m, err
		}
	}
	movs, err := s.movimientos(ctx, empresas, anio, desde, hasta, inmueble, 0)
	if err != nil {
		return m, err
	}
	inicio := time.Date(anio, time.Month(desde), 1, 0, 0, 0, 0, time.UTC)
	fin := finDeMes(anio, hasta)
	unidades, err := s.Unidades(ctx, empresa, inmueble, fin)
	if err != nil {
		return m, err
	}
	// a tag keeps the units that carry it (with their components)
	if etiqueta != 0 {
		rows, err := s.pool.Query(ctx, `SELECT objeto_id FROM etiqueta_asignaciones WHERE objeto = 'unidad' AND etiqueta_id = $1`, etiqueta)
		if err != nil {
			return m, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return m, err
		}
		con := map[int64]bool{}
		for _, id := range ids {
			con[id] = true
		}
		var quedan []Unidad
		for _, u := range unidades {
			if con[u.ID] {
				quedan = append(quedan, u)
			}
		}
		unidades = quedan
	}
	antes, err := s.Unidades(ctx, empresa, inmueble, inicio.AddDate(0, 0, -1))
	if err != nil {
		return m, err
	}
	previo := map[int64]Unidad{}
	for _, u := range antes {
		previo[u.ID] = u
	}
	porUnidad := map[int64]*FilaMatriz{}
	for _, u := range unidades {
		p := previo[u.ID]
		f := &FilaMatriz{Unidad: u, Ampliacion: u.Ampliado - p.Ampliado,
			AreaVentas: (u.Retirado + u.Vendido) - (p.Retirado + p.Vendido), SaldoArea: u.SaldoArea()}
		porUnidad[u.ID] = f
	}
	for _, mv := range movs {
		f := porUnidad[mv.Activo.UnidadID]
		if f == nil {
			continue
		}
		f.Costo.sumar(mv.Costo)
		if libro == "tributario" {
			f.Dep.sumar(mv.Trib)
		} else {
			f.Dep.sumar(mv.NIIF)
		}
		f.Componentes++
	}

	// units come ordered by floor and section; subtotals close each group
	var seccion, nivel FilaMatriz
	cerrarSeccion := func() {
		if seccion.Titulo != "" {
			m.Filas = append(m.Filas, seccion)
		}
		seccion = FilaMatriz{}
	}
	cerrarNivel := func() {
		cerrarSeccion()
		if nivel.Titulo != "" {
			m.Filas = append(m.Filas, nivel)
		}
		nivel = FilaMatriz{}
	}
	var nivelID int
	var sec string
	var verticales []FilaMatriz // what each subtotal should equal
	for _, u := range unidades {
		f := *porUnidad[u.ID]
		// a unit sold before the range does not move in it
		vendida := u.Vendida()
		if consolidado {
			vendida = u.VendidaTotal
		}
		if vendida && f.SaldoArea == 0 && f.AreaVentas == 0 && f.Costo == (Libro{}) && f.Dep == (Libro{}) {
			continue
		}
		if u.NivelID != nivelID {
			cerrarNivel()
			nivelID, sec = u.NivelID, ""
			nivel = FilaMatriz{Titulo: "Total nivel " + u.Nivel, Nivel: 2}
		}
		if u.Seccion != sec {
			cerrarSeccion()
			sec = u.Seccion
			seccion = FilaMatriz{Titulo: nombresSeccion[u.Seccion], Nivel: 1}
		}
		m.Filas = append(m.Filas, f)
		verticales = append(verticales, f)
		seccion.sumar(f)
		nivel.sumar(f)
		m.Total.sumar(f)
	}
	cerrarNivel()
	m.Total.Titulo, m.Total.Nivel = "Total "+inm.Nombre, 3

	// validation: totals against the rows, and each row across
	var suma FilaMatriz
	for _, f := range verticales {
		suma.sumar(f)
		if f.Costo.Inicial+f.Adiciones()-f.Costo.Retiros != f.Costo.Final() ||
			f.Dep.Inicial+f.Dep.Cargos+f.Dep.Transferencias-f.Dep.Retiros != f.Dep.Final() {
			m.Descuadres = append(m.Descuadres, "la unidad "+f.Unidad.Numero+" no cierra horizontalmente")
		}
		if f.Dep.Final() > f.Costo.Final() {
			m.Descuadres = append(m.Descuadres, "la depreciación acumulada de la unidad "+f.Unidad.Numero+" supera su costo")
		}
	}
	var niveles FilaMatriz
	for _, f := range m.Filas {
		if f.Nivel == 2 {
			niveles.sumar(f)
		}
	}
	if suma.Costo != m.Total.Costo || suma.Dep != m.Total.Dep || niveles.Costo != m.Total.Costo || niveles.Dep != m.Total.Dep {
		m.Descuadres = append(m.Descuadres, "los subtotales no suman el total")
	}
	m.Cuadra = len(m.Descuadres) == 0
	return m, nil
}
