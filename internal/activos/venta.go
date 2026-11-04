package activos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// LineaVenta is what the sale of a unit retires from one asset: the whole
// balance of the unit's own components, and the alícuota share of each
// common area.
type LineaVenta struct {
	Activo     Activo
	Unidad     string     // the unit the asset belongs to
	Porcentaje money.Rate // of the asset's balance
	Total      bool       // the whole balance leaves (a disposal)
	Parte      Parcial
	Precio     money.Amount // the sale price allocated to the component
}

// Neto is the carrying amount retired.
func (l LineaVenta) Neto() money.Precise { return l.Parte.Costo - l.Parte.DepNIIF }

// PlanVenta is the sale of an exclusive unit before it is recorded, for
// the user to review.
type PlanVenta struct {
	Unidad      Unidad
	Fecha       time.Time
	Precio      money.Amount
	Absorbe     bool
	Componentes []LineaVenta
	Comunes     []LineaVenta
	// alícuota of the unit over those of the exclusive units still held
	Alicuota, Restante money.Rate
	Total              Parcial
	Avisos             []string
}

// CostoNeto is the net cost of the sale (655): carrying amount of all that
// leaves.
func (p PlanVenta) CostoNeto() money.Precise { return p.Total.Costo - p.Total.DepNIIF }

// Resultado is the gain (positive) or loss of the sale.
func (p PlanVenta) Resultado() money.Precise { return money.PreciseFrom(p.Precio) - p.CostoNeto() }

// VentaUnidad is a recorded sale of a unit.
type VentaUnidad struct {
	ID            int64
	UnidadID      int64
	Fecha         time.Time
	PrecioVenta   money.Amount
	Absorbe       bool
	Glosa         string
	ComprobanteID int64
	Comprobante   string
}

// PlanificarVenta works out the sale of an exclusive unit at fecha: its
// components leave whole, at their balance, with the price allocated in
// proportion to their cost; when absorbe, every common area of the
// property gives up the unit's share of what it still holds, its alícuota
// over the alícuotas of the exclusive units not yet sold (so the last unit
// sold takes the remainder), so the company stops depreciating corridors
// and stairs that now belong to the owners' board.
func (s *Service) PlanificarVenta(ctx context.Context, empresa int, unidad int64, fecha time.Time, precio money.Amount, absorbe bool) (PlanVenta, error) {
	u, err := s.Unidad(ctx, empresa, unidad)
	if err != nil {
		return PlanVenta{}, err
	}
	p := PlanVenta{Unidad: u, Fecha: fecha, Precio: precio, Absorbe: absorbe, Alicuota: u.Alicuota}
	var errs contab.ValidationError
	if u.Seccion != Exclusiva {
		errs = append(errs, "solo se venden unidades de propiedad exclusiva")
	}
	if u.Rol != Propietaria {
		errs = append(errs, "la empresa no es propietaria de la unidad")
	}
	if u.Vendida() {
		errs = append(errs, "la empresa ya vendió su parte de la unidad")
	}
	if fecha.IsZero() {
		errs = append(errs, "indique la fecha de la venta")
	}
	if precio < 0 {
		errs = append(errs, "el precio de venta no puede ser negativo")
	}
	if len(errs) > 0 {
		return p, errs
	}

	comps, err := s.componentes(ctx, empresa, unidad, fecha)
	if err != nil {
		return p, err
	}
	var base money.Precise
	for _, a := range comps {
		base += a.CostoVigente()
	}
	var asignado money.Amount
	for i, a := range comps {
		l := LineaVenta{Activo: a, Unidad: u.Numero, Porcentaje: cien, Total: true,
			Parte: Parcial{Costo: a.CostoVigente(), Residual: a.ResidualVigente(), DepNIIF: a.AcumNIIF, DepTrib: a.AcumTrib}}
		if i == len(comps)-1 {
			l.Precio = precio - asignado
		} else if base > 0 {
			l.Precio = money.PreciseFrom(precio).MulDiv(int64(a.CostoVigente()), int64(base)).Cents()
		}
		asignado += l.Precio
		p.Componentes = append(p.Componentes, l)
		p.Total.sumar(l.Parte)
	}
	if len(comps) == 0 {
		if u.Clasificacion == Existencia {
			p.Avisos = append(p.Avisos, "la unidad es existencia (20/21): su costo de venta se registra con la venta de la mercadería; "+
				"aquí se registra la salida del área y la absorción de los bienes comunes")
		} else {
			p.Avisos = append(p.Avisos, "la unidad no tiene componentes registrados como activos")
		}
	}

	if absorbe {
		if err := s.planComunes(ctx, empresa, &p); err != nil {
			return p, err
		}
	}
	return p, nil
}

func (s *Service) planComunes(ctx context.Context, empresa int, p *PlanVenta) error {
	u := p.Unidad
	// the exclusive units this company still owns
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(alicuota), 0) FROM unidades x WHERE x.inmueble_id=$1 AND x.seccion='exclusiva'
		AND EXISTS (SELECT 1 FROM unidad_cuotas q WHERE q.unidad_id = x.id AND q.empresa_id = $2 AND q.rol = 'propietaria')
		AND NOT EXISTS (SELECT 1 FROM unidad_ventas v WHERE v.unidad_id = x.id AND v.empresa_id = $2)`, u.InmuebleID, empresa).Scan(&p.Restante); err != nil {
		return err
	}
	if u.Alicuota <= 0 {
		p.Avisos = append(p.Avisos, "la unidad no tiene alícuota: no se absorbe parte de los bienes comunes")
		return nil
	}
	pct := proporcion(u.Alicuota, p.Restante)
	rows, err := s.pool.Query(ctx, `SELECT a.id, x.numero FROM activos a JOIN unidades x ON x.id = a.unidad_id
		WHERE x.inmueble_id=$1 AND x.seccion='comun' AND a.empresa_id=$2
			AND NOT EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id)
		ORDER BY x.numero, a.codigo`, u.InmuebleID, empresa)
	if err != nil {
		return err
	}
	type comun struct {
		ID     int64
		Numero string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[comun])
	if err != nil {
		return err
	}
	if len(list) == 0 {
		p.Avisos = append(p.Avisos, "el inmueble no tiene bienes comunes registrados como activos")
	}
	for _, c := range list {
		a, err := s.Activo(ctx, empresa, c.ID)
		if err != nil {
			return err
		}
		if a.CostoVigente() <= 0 {
			continue
		}
		l := LineaVenta{Activo: a, Unidad: c.Numero, Porcentaje: pct, Total: pct >= cien}
		if l.Total {
			l.Porcentaje = cien
			l.Parte = Parcial{Costo: a.CostoVigente(), Residual: a.ResidualVigente(), DepNIIF: a.AcumNIIF, DepTrib: a.AcumTrib}
		} else {
			l.Parte = partes(a, pct)
		}
		p.Comunes = append(p.Comunes, l)
		p.Total.sumar(l.Parte)
	}
	return nil
}

// componentes are a unit's assets still held, at their balance.
func (s *Service) componentes(ctx context.Context, empresa int, unidad int64, fecha time.Time) ([]Activo, error) {
	var ids []int64
	rows, err := s.pool.Query(ctx, `SELECT a.id FROM activos a WHERE a.empresa_id=$1 AND a.unidad_id=$2 AND a.fecha_adquisicion <= $3
		AND NOT EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id) ORDER BY a.codigo`, empresa, unidad, fecha)
	if err != nil {
		return nil, err
	}
	if ids, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return nil, err
	}
	var out []Activo
	for _, id := range ids {
		a, err := s.Activo(ctx, empresa, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// VenderUnidad records the sale planned by PlanificarVenta with one
// voucher: for every asset that leaves, debit 39 with its accumulated
// depreciation and the net cost account (655) with its carrying amount,
// credit its asset account. The unit's area leaves with it. The sale
// itself is invoiced apart (12x against 756 and IGV); its receivable can
// be swapped for bills of exchange.
func (s *Service) VenderUnidad(ctx context.Context, empresa, usuario int, unidad int64, fecha time.Time, precio money.Amount,
	absorbe bool, glosa string) (PlanVenta, int64, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return PlanVenta{}, 0, err
	}
	if cfg.Subdiario == "" {
		return PlanVenta{}, 0, contab.ValidationError{"configure el subdiario de los asientos de activos fijos"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PlanVenta{}, 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return PlanVenta{}, 0, err
	}
	p, err := s.PlanificarVenta(ctx, empresa, unidad, fecha, precio, absorbe)
	if err != nil {
		return p, 0, err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1 AND fecha > $2)`, unidad, fecha).Scan(&posterior)
	if posterior {
		return p, 0, contab.ValidationError{"la unidad tiene movimientos de área posteriores a la fecha de venta"}
	}
	for _, l := range append(append([]LineaVenta{}, p.Componentes...), p.Comunes...) {
		if err := fechaDeRetiro(ctx, tx, empresa, l.Activo, fecha, "la venta"); err != nil {
			return p, 0, err
		}
		if cfg.contraBaja(l.Activo, Venta) == "" {
			return p, 0, contab.ValidationError{"configure la cuenta de costo neto de enajenación (655) de la categoría o de la empresa"}
		}
	}
	glosa = strings.ToUpper(strings.TrimSpace(glosa))
	if glosa == "" {
		glosa = strings.ToUpper(fmt.Sprintf("VENTA UNIDAD %s %s %s", p.Unidad.Numero, p.Unidad.Inmueble, p.Unidad.Descripcion))
	}
	glosa = recortar(glosa, 60)
	var ventaID int64
	if err := tx.QueryRow(ctx, `INSERT INTO unidad_ventas (empresa_id, unidad_id, fecha, precio_venta, absorbe, glosa, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, empresa, unidad, fecha, precio, absorbe, glosa, nullUsuario(usuario)).Scan(&ventaID); err != nil {
		return p, 0, err
	}
	// the area leaves physically when the last owner sells
	var otras bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_cuotas q WHERE q.unidad_id=$1 AND q.rol='propietaria' AND q.empresa_id<>$2
		AND NOT EXISTS (SELECT 1 FROM unidad_ventas v WHERE v.unidad_id = q.unidad_id AND v.empresa_id = q.empresa_id))`, unidad, empresa).Scan(&otras)
	if saldo := p.Unidad.SaldoArea(); saldo > 0 && !otras {
		if _, err := tx.Exec(ctx, `INSERT INTO unidad_areas (empresa_id, unidad_id, fecha, tipo, area, glosa, venta_id)
			VALUES ($1,$2,$3,'venta',$4,$5,$6)`, empresa, unidad, fecha, saldo, glosa, ventaID); err != nil {
			return p, 0, err
		}
	}
	var op operacion
	for _, l := range p.Componentes {
		op.baja(l.Activo, Baja{Fecha: fecha, Tipo: Venta, PrecioVenta: l.Precio}, cfg.contraBaja(l.Activo, Venta))
	}
	for _, l := range p.Comunes {
		if l.Total {
			op.baja(l.Activo, Baja{Fecha: fecha, Tipo: Venta, Glosa: recortar("BIEN COMUN "+glosa, 60)}, cfg.contraBaja(l.Activo, Venta))
		} else {
			op.parcial(l.Activo, Retiro{Fecha: fecha, Tipo: Venta, Porcentaje: l.Porcentaje, Glosa: recortar("ALICUOTA "+glosa, 60)}, cfg.contraBaja(l.Activo, Venta))
		}
	}
	vid, err := s.asentar(ctx, tx, empresa, usuario, cfg.Subdiario, fecha, glosa, op, ventaID, 0)
	if err != nil {
		return p, 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE unidad_ventas SET comprobante_id=$2 WHERE id=$1`, ventaID, nullID(vid)); err != nil {
		s.anularComprobante(ctx, empresa, vid)
		return p, 0, err
	}
	return p, ventaID, tx.Commit(ctx)
}

func (s *Service) Ventas(ctx context.Context, empresa int, unidad int64) ([]VentaUnidad, error) {
	rows, err := s.pool.Query(ctx, `SELECT v.id, v.unidad_id, v.fecha, v.precio_venta, v.absorbe, v.glosa, COALESCE(v.comprobante_id, 0),
			COALESCE(k.subdiario || '-' || k.numero, '')
		FROM unidad_ventas v LEFT JOIN comprobantes k ON k.id = v.comprobante_id
		WHERE v.empresa_id=$1 AND v.unidad_id=$2 ORDER BY v.fecha`, empresa, unidad)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (VentaUnidad, error) {
		var v VentaUnidad
		err := r.Scan(&v.ID, &v.UnidadID, &v.Fecha, &v.PrecioVenta, &v.Absorbe, &v.Glosa, &v.ComprobanteID, &v.Comprobante)
		return v, err
	})
}

// AnularVenta undoes the sale of a unit: its disposals, retirements and
// area movement go, and its voucher is annulled. It must be the last sale
// of the property that absorbed common areas (later absorptions were
// computed with this unit already sold), and no month from its own may
// have been computed.
func (s *Service) AnularVenta(ctx context.Context, empresa int, id int64) error {
	var v VentaUnidad
	var inmueble int
	err := s.pool.QueryRow(ctx, `SELECT v.unidad_id, v.fecha, v.absorbe, COALESCE(v.comprobante_id, 0), u.inmueble_id
		FROM unidad_ventas v JOIN unidades u ON u.id = v.unidad_id WHERE v.id=$1 AND v.empresa_id=$2`, id, empresa).Scan(&v.UnidadID,
		&v.Fecha, &v.Absorbe, &v.ComprobanteID, &inmueble)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"la venta no existe"}
	}
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return err
	}
	if err := sinCalculoDesde(ctx, tx, empresa, v.Fecha, "anular la venta"); err != nil {
		return err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_ventas w JOIN unidades u ON u.id = w.unidad_id
			WHERE u.inmueble_id=$1 AND w.absorbe AND w.empresa_id=$4 AND (w.fecha, w.id) > ($2, $3))
		OR EXISTS (SELECT 1 FROM activos_retiros r JOIN activos a ON a.id = r.activo_id JOIN unidades u ON u.id = a.unidad_id
			WHERE u.inmueble_id=$1 AND u.seccion='comun' AND a.empresa_id=$4 AND r.fecha > $2)`, inmueble, v.Fecha, id, empresa).Scan(&posterior)
	if v.Absorbe && posterior {
		return contab.ValidationError{"hay ventas o retiros posteriores de bienes comunes del inmueble; anúlelos primero"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_ventas WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if err := s.anularComprobante(ctx, empresa, v.ComprobanteID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
