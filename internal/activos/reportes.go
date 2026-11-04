package activos

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/etiquetas"
	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

// Libro is the movement of one book (cost or accumulated depreciation)
// over a range of months. Transferencias are reclassifications between
// accounts: positive what enters, negative what leaves.
type Libro struct {
	Inicial, Cargos, Retiros, Transferencias money.Precise
}

func (l Libro) Final() money.Precise { return l.Inicial + l.Cargos - l.Retiros + l.Transferencias }

func (l *Libro) sumar(o Libro) {
	l.Inicial += o.Inicial
	l.Cargos += o.Cargos
	l.Retiros += o.Retiros
	l.Transferencias += o.Transferencias
}

// Movimiento is an asset's movement from the first day of month desde to
// the last of hasta: cost (Cargos are acquisitions), NIIF and tax
// depreciation.
type Movimiento struct {
	Activo Activo
	Costo  Libro
	NIIF   Libro
	Trib   Libro
}

// Neto is the closing carrying amount.
func (m Movimiento) Neto() money.Precise { return m.Costo.Final() - m.NIIF.Final() }

// Movimientos lists the assets held at some point of anio from month desde
// to hasta, with their movement.
func (s *Service) Movimientos(ctx context.Context, empresa, anio, desde, hasta int) ([]Movimiento, error) {
	return s.movimientos(ctx, []int{empresa}, anio, desde, hasta, 0, 0)
}

// MovimientosEtiqueta narrows Movimientos to the assets that carry a tag,
// their own or their unit's (zero: all).
func (s *Service) MovimientosEtiqueta(ctx context.Context, empresa, anio, desde, hasta, etiqueta int) ([]Movimiento, error) {
	return s.movimientos(ctx, []int{empresa}, anio, desde, hasta, 0, etiqueta)
}

// movimientos reads the movement of the assets of some companies (several
// for the consolidated view of a co-owned property), narrowed to the
// components of a property's units when inmueble is not zero, and to a tag
// when etiqueta is not.
func (s *Service) movimientos(ctx context.Context, empresas []int, anio, desde, hasta, inmueble, etiqueta int) ([]Movimiento, error) {
	if desde < 1 || hasta > 12 || desde > hasta {
		return nil, contab.ValidationError{"rango de meses inválido"}
	}
	inicio := time.Date(anio, time.Month(desde), 1, 0, 0, 0, 0, time.UTC)
	fin := finDeMes(anio, hasta)
	rows, err := s.pool.Query(ctx, `SELECT `+activoCols+`,
			COALESCE((SELECT sum(d.cargo_niif) FROM activos_depreciacion d WHERE d.activo_id = a.id AND (d.anio, d.mes) < ($2, $3)), 0),
			COALESCE((SELECT sum(d.cargo_trib) FROM activos_depreciacion d WHERE d.activo_id = a.id AND (d.anio, d.mes) < ($2, $3)), 0),
			COALESCE((SELECT sum(d.cargo_niif) FROM activos_depreciacion d WHERE d.activo_id = a.id AND d.anio = $2 AND d.mes BETWEEN $3 AND $4), 0),
			COALESCE((SELECT sum(d.cargo_trib) FROM activos_depreciacion d WHERE d.activo_id = a.id AND d.anio = $2 AND d.mes BETWEEN $3 AND $4), 0),
			`+retiradoHasta(7)+`, `+retiradoHasta(6)+
		activoFrom+` WHERE a.empresa_id = ANY($1) AND (b.fecha IS NULL OR b.fecha >= $5)
			AND COALESCE((SELECT r.fecha FROM unidad_reclasificaciones r WHERE r.id = a.reclasificacion_id), a.fecha_adquisicion) <= $6
			AND ($8 = 0 OR a.unidad_id IN (SELECT u.id FROM unidades u WHERE u.inmueble_id = $8)) AND `+etiquetas.FiltroActivo(9)+`
		ORDER BY c.codigo, a.codigo`, empresas, anio, desde, hasta, inicio, fin, inicio.AddDate(0, 0, -1), inmueble, etiqueta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Movimiento, error) {
		var antesN, antesT, periodoN, periodoT money.Precise
		var retAntes, retHasta Parcial
		a, err := scanActivo(r, &antesN, &antesT, &periodoN, &periodoT, &retAntes.Costo, &retAntes.Residual, &retAntes.DepNIIF,
			&retAntes.DepTrib, &retHasta.Costo, &retHasta.Residual, &retHasta.DepNIIF, &retHasta.DepTrib)
		if err != nil {
			return Movimiento{}, err
		}
		a.Retirado = retHasta
		m := Movimiento{Activo: a}
		// partial retirements before the range lower the opening balance;
		// those inside it are retirements of the period. An asset that came
		// from a reclassification inside the range enters by transfer, with
		// the depreciation it carried.
		alta := a.FechaAdquisicion
		if !a.Transferido.IsZero() {
			alta = a.Transferido
		}
		m.NIIF = Libro{Inicial: a.DepInicialNIIF + antesN - retAntes.DepNIIF, Cargos: periodoN}
		m.Trib = Libro{Inicial: a.DepInicialTrib + antesT - retAntes.DepTrib, Cargos: periodoT}
		switch {
		case alta.Before(inicio):
			m.Costo.Inicial = a.Costo - retAntes.Costo
		case !a.Transferido.IsZero():
			m.Costo.Transferencias = a.Costo
			m.NIIF.Inicial -= a.DepInicialNIIF
			m.NIIF.Transferencias = a.DepInicialNIIF
			m.Trib.Inicial -= a.DepInicialTrib
			m.Trib.Transferencias = a.DepInicialTrib
		default:
			m.Costo.Cargos = a.Costo
		}
		m.Costo.Retiros = retHasta.Costo - retAntes.Costo
		m.NIIF.Retiros = retHasta.DepNIIF - retAntes.DepNIIF
		m.Trib.Retiros = retHasta.DepTrib - retAntes.DepTrib
		if b := a.Baja; b != nil && !b.Fecha.After(fin) {
			if b.Tipo == Transferencia {
				m.Costo.Transferencias -= b.Costo
				m.NIIF.Transferencias -= b.DepNIIF
				m.Trib.Transferencias -= b.DepTrib
			} else {
				m.Costo.Retiros += b.Costo
				m.NIIF.Retiros += b.DepNIIF
				m.Trib.Retiros += b.DepTrib
			}
		}
		return m, nil
	})
}

// Fila is a roll-forward line: one category, or the total.
type Fila struct {
	Codigo, Descripcion string
	Naturaleza          string
	Activos             int
	Costo, NIIF         Libro
}

func (f Fila) Neto() money.Precise { return f.Costo.Final() - f.NIIF.Final() }

// RollForward groups the movement by category for the notes to the
// financial statements, with the total last.
func RollForward(movs []Movimiento) []Fila {
	return rollForward(movs, func(m Movimiento) (string, string, string) {
		return fmt.Sprint(m.Activo.CategoriaID), m.Activo.Categoria, m.Activo.Naturaleza
	})
}

// RollForwardEtiquetas groups the movement by the tag each asset carries
// in a dimension (por: asset id to tag name), "Sin etiqueta" for the rest.
func RollForwardEtiquetas(movs []Movimiento, por map[int64]string) []Fila {
	return rollForward(movs, func(m Movimiento) (string, string, string) {
		if n, ok := por[m.Activo.ID]; ok {
			return n, n, ""
		}
		return "", "Sin etiqueta", ""
	})
}

func rollForward(movs []Movimiento, grupo func(Movimiento) (clave, descripcion, naturaleza string)) []Fila {
	var out []Fila
	pos := map[string]int{}
	total := Fila{Descripcion: "TOTAL"}
	for _, m := range movs {
		k, desc, nat := grupo(m)
		i, ok := pos[k]
		if !ok {
			i = len(out)
			pos[k] = i
			out = append(out, Fila{Descripcion: desc, Naturaleza: nat})
		}
		out[i].Activos++
		out[i].Costo.sumar(m.Costo)
		out[i].NIIF.sumar(m.NIIF)
		total.Activos++
		total.Costo.sumar(m.Costo)
		total.NIIF.sumar(m.NIIF)
	}
	return append(out, total)
}

// Diferencia compares both books of an asset (NIC 12).
type Diferencia struct {
	Movimiento
	LibrosNIIF       money.Precise // carrying amount
	BaseTributaria   money.Precise // cost less tax depreciation
	Temporaria       money.Precise // positive: taxable (deferred tax liability)
	Adicion          money.Precise // to add in the annual return
	Deduccion        money.Precise // to deduct
	ImpuestoDiferido money.Precise // Temporaria at the income tax rate
}

// Diferencias measures the temporary difference of each asset at the close
// and the period's addition or deduction: depreciation booked beyond the
// tax charge is added back, and on disposal the difference in net cost
// reverses.
func Diferencias(movs []Movimiento) ([]Diferencia, Diferencia) {
	var out []Diferencia
	var total Diferencia
	for _, m := range movs {
		d := Diferencia{Movimiento: m}
		d.LibrosNIIF = m.Costo.Final() - m.NIIF.Final()
		d.BaseTributaria = m.Costo.Final() - m.Trib.Final()
		d.Temporaria = d.LibrosNIIF - d.BaseTributaria
		if x := (m.NIIF.Cargos - m.Trib.Cargos) + (m.Trib.Retiros - m.NIIF.Retiros); x > 0 {
			d.Adicion = x
		} else {
			d.Deduccion = -x
		}
		d.ImpuestoDiferido = d.Temporaria.MulDiv(pe.TasaRenta, 10000)
		out = append(out, d)
		total.LibrosNIIF += d.LibrosNIIF
		total.BaseTributaria += d.BaseTributaria
		total.Temporaria += d.Temporaria
		total.Adicion += d.Adicion
		total.Deduccion += d.Deduccion
		total.ImpuestoDiferido += d.ImpuestoDiferido
	}
	return out, total
}

// PLE builds format 7.1 for the year from the tax book. The CUO is the
// asset's acquisition voucher, or else the year's last depreciation
// voucher that charged it, at the asset's own credit line.
func (s *Service) PLE(ctx context.Context, empresa, anio int) (string, error) {
	movs, err := s.Movimientos(ctx, empresa, anio, 1, 12)
	if err != nil {
		return "", err
	}
	if len(movs) == 0 {
		return "", nil
	}
	type cuo struct {
		cuo  string
		line int
	}
	cuos := map[int64]cuo{}
	rows, err := s.pool.Query(ctx, `SELECT a.id, k.subdiario || '-' || k.numero,
			COALESCE((SELECT min(l.secuencia) FROM comprobante_lineas l WHERE l.comprobante_id = k.id AND l.cuenta = a.cta_activo), 1)
		FROM activos a JOIN comprobantes k ON k.id = a.comprobante_id WHERE a.empresa_id = $1
		UNION ALL
		(SELECT DISTINCT ON (d.activo_id) d.activo_id, k.subdiario || '-' || k.numero,
			COALESCE((SELECT min(l.secuencia) FROM comprobante_lineas l WHERE l.comprobante_id = k.id AND l.cuenta = a.cta_depreciacion
					AND l.num_doc = a.codigo),
				(SELECT min(l.secuencia) FROM comprobante_lineas l WHERE l.comprobante_id = k.id AND l.cuenta = a.cta_depreciacion), 1)
		FROM activos_depreciacion d JOIN activos a ON a.id = d.activo_id
		JOIN activos_calculos c ON c.empresa_id = d.empresa_id AND c.anio = d.anio AND c.mes = d.mes
		JOIN comprobantes k ON k.id = c.comprobante_id AND k.estado = 'V'
		WHERE d.empresa_id = $1 AND d.anio = $2 AND a.comprobante_id IS NULL
		ORDER BY d.activo_id, d.mes DESC)`, empresa, anio)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id int64
		var c cuo
		if err := rows.Scan(&id, &c.cuo, &c.line); err != nil {
			return "", err
		}
		cuos[id] = c
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	out := make([]pe.ActivoPLE, 0, len(movs))
	for _, m := range movs {
		a := m.Activo
		c, ok := cuos[a.ID]
		if !ok {
			c = cuo{cuo: a.Codigo, line: 1}
		}
		out = append(out, pe.ActivoPLE{CUO: c.cuo, Correlativo: fmt.Sprintf("M%04d", c.line), Codigo: a.Codigo, Catalogo: a.Catalogo,
			CodigoExistencia: a.CodigoExistencia, Cuenta: a.CtaActivo, Estado: a.Estado, Descripcion: a.Descripcion, Marca: a.Marca,
			Modelo: a.Modelo, Serie: a.Serie, SaldoInicial: m.Costo.Inicial.Cents(), Adquisiciones: m.Costo.Cargos.Cents(),
			Retiros: m.Costo.Retiros.Cents(), OtrosAjustes: m.Costo.Transferencias.Cents(), FechaAdquisicion: a.FechaAdquisicion,
			FechaInicioUso: a.FechaInicioUso, Porcentaje: a.TasaTributaria, DepAnterior: m.Trib.Inicial.Cents(),
			DepEjercicio: m.Trib.Cargos.Cents(), DepRetiros: m.Trib.Retiros.Cents(), DepOtrosAjustes: m.Trib.Transferencias.Cents()})
	}
	return pe.ActivosFijos(anio, out), nil
}
