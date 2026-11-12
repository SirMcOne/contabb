package facturacion

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/series"
)

// Serial numbers: facturas, boletas and sales guías take out the serials
// of the goods kept by unit, credit notes for returns bring them back. The
// serials print appended to the item's description. A draft may leave
// them out; issuing it requires them (obligatorio).

// esDevolucion tells the credit notes that return goods.
func esDevolucion(v cpe.Comprobante) bool {
	return v.Tipo == cpe.NotaCredito && (v.TipoNotaCredito == 1 || v.TipoNotaCredito == 6 || v.TipoNotaCredito == 7)
}

func (s *Service) validarSeriesCPE(ctx context.Context, empresa int, id int64, v *cpe.Comprobante, obligatorio bool) error {
	venta := v.Tipo == cpe.Factura || v.Tipo == cpe.Boleta
	if !venta && !esDevolucion(*v) {
		for i := range v.Items {
			v.Items[i].Series = nil
		}
	}
	var lineas []series.Linea
	for i := range v.Items {
		it := &v.Items[i]
		it.Series = series.Parse(strings.Join(it.Series, ","))
		it.Descripcion = series.Descripcion(it.Descripcion, it.Series)
		if !it.AnticipoRegularizacion {
			lineas = append(lineas, series.Linea{N: i + 1, Producto: it.Producto, Cantidad: it.Cantidad, Series: it.Series})
		}
	}
	if !venta && !esDevolucion(*v) {
		return nil
	}
	// a sale delivered with guías carries its serials in them
	if len(v.Guias) > 0 {
		obligatorio = false
	}
	excluir := []series.Ref{{Origen: series.CPE, ID: id}}
	var citadas []string
	for _, g := range v.Guias {
		citadas = append(citadas, g.SerieNumero)
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM guias WHERE empresa_id=$1
		AND (cpe_id=$2 OR serie || '-' || numero = ANY($3)
			OR orden_id IN (SELECT orden_id FROM ordenes_venta_canjes WHERE cpe_id=$2))`, empresa, id, citadas)
	if err != nil {
		return err
	}
	guias, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, g := range guias {
		excluir = append(excluir, series.Ref{Origen: series.Guia, ID: g})
	}
	if errs := series.Validar(ctx, s.pool, empresa, lineas, esDevolucion(*v), obligatorio, excluir); len(errs) > 0 {
		return contab.ValidationError(errs)
	}
	return nil
}

func (s *Service) validarSeriesGuia(ctx context.Context, empresa int, id, cpeID, ordenID int64, g *gre.Guia, obligatorio bool) error {
	venta := g.Motivo == "01" || g.Motivo == "03" || g.Motivo == "14"
	var lineas []series.Linea
	for i := range g.Items {
		it := &g.Items[i]
		if !venta {
			it.Series = nil
		}
		it.Series = series.Parse(strings.Join(it.Series, ","))
		it.Descripcion = series.Descripcion(it.Descripcion, it.Series)
		lineas = append(lineas, series.Linea{N: i + 1, Producto: it.Codigo, Cantidad: it.Cantidad, Series: it.Series})
	}
	if !venta {
		return nil
	}
	// the vouchers of the same sale: the one it was made from and those of its order
	excluir := []series.Ref{{Origen: series.Guia, ID: id}, {Origen: series.CPE, ID: cpeID}}
	if ordenID != 0 {
		rows, err := s.pool.Query(ctx, `SELECT DISTINCT cpe_id FROM ordenes_venta_canjes WHERE orden_id=$1`, ordenID)
		if err != nil {
			return err
		}
		cpes, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, c := range cpes {
			excluir = append(excluir, series.Ref{Origen: series.CPE, ID: c})
		}
	}
	if errs := series.Validar(ctx, s.pool, empresa, lineas, false, obligatorio, excluir); len(errs) > 0 {
		return contab.ValidationError(errs)
	}
	return nil
}
