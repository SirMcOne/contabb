package activos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/localization/pe"
)

// Reclasificacion moves a unit between real-estate inventory (20/21),
// investment property (31) and own use (33).
type Reclasificacion struct {
	ID            int64
	UnidadID      int64
	Fecha         time.Time
	Desde, Hacia  string
	ComprobanteID int64
	Comprobante   string
	// between 31 and 33: the category each component (by asset id) moves to
	Categorias map[int64]int
	// from inventory: the components that enter as assets, at the cost the
	// inventory carried (category, component, cost, code, life and rate)
	Nuevos []Activo
}

// naturalezaDe is the asset nature a classification holds its components in.
func naturalezaDe(clasificacion string) string {
	if clasificacion == Inversion {
		return pe.Inversion
	}
	return pe.Tangible
}

// Reclasificar records the reclassification of a unit at fecha with one
// voucher. Between 31 and 33 each component leaves by transfer and goes on
// as a new asset of the destination category with the same cost and the
// accumulated depreciation it carried (debit the new asset account and the
// old 39, credit the old asset account and the new 39), so its
// depreciation continues from that month. To inventory the components
// leave at their carrying amount (debit 39 and 20/21, credit the asset
// account); from inventory they enter at the cost given (debit the asset
// account, credit 20/21).
func (s *Service) Reclasificar(ctx context.Context, empresa, usuario int, unidad int64, r Reclasificacion) (Reclasificacion, error) {
	u, err := s.Unidad(ctx, empresa, unidad)
	if err != nil {
		return r, err
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return r, err
	}
	r.UnidadID, r.Desde = unidad, u.Clasificacion
	var errs contab.ValidationError
	if u.Rol != Propietaria {
		errs = append(errs, "la empresa no es propietaria de la unidad")
	}
	switch {
	case r.Hacia != Existencia && r.Hacia != Inversion && r.Hacia != UsoPropio:
		errs = append(errs, "elija la clasificación de destino")
	case r.Hacia == r.Desde:
		errs = append(errs, "la unidad ya tiene esa clasificación")
	}
	if u.Vendida() {
		errs = append(errs, "la unidad fue vendida")
	}
	if u.Seccion != Exclusiva && (r.Hacia == Existencia || r.Desde == Existencia) {
		errs = append(errs, "solo las unidades exclusivas pasan a o desde existencias")
	}
	if r.Fecha.IsZero() {
		errs = append(errs, "indique la fecha de la reclasificación")
	}
	if cfg.Subdiario == "" {
		errs = append(errs, "configure el subdiario de los asientos de activos fijos")
	}
	if (r.Hacia == Existencia || r.Desde == Existencia) && cfg.CtaExistencias == "" {
		errs = append(errs, "configure la cuenta de existencias inmobiliarias (20/21) en Categorías → Configuración")
	}
	if len(errs) > 0 {
		return r, errs
	}
	comps, err := s.componentes(ctx, empresa, unidad, r.Fecha)
	if err != nil {
		return r, err
	}
	if r.Desde != Existencia && len(comps) == 0 {
		return r, contab.ValidationError{"la unidad no tiene componentes que reclasificar"}
	}
	if r.Desde == Existencia && len(r.Nuevos) == 0 {
		return r, contab.ValidationError{"indique los componentes (terreno, edificación, equipos) con los que la unidad entra como activo"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return r, err
	}
	for _, a := range comps {
		if err := fechaDeRetiro(ctx, tx, empresa, a, r.Fecha, "la reclasificación"); err != nil {
			return r, err
		}
	}
	if err := tx.QueryRow(ctx, `INSERT INTO unidad_reclasificaciones (empresa_id, unidad_id, fecha, desde, hacia, usuario_id)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, empresa, unidad, r.Fecha, r.Desde, r.Hacia, nullUsuario(usuario)).Scan(&r.ID); err != nil {
		return r, err
	}

	// new assets are saved through Guardar (its validations), outside tx;
	// they are deleted again if the reclassification fails
	var creados []int64
	defer func() {
		if creados != nil {
			for _, id := range creados {
				s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM activos WHERE id=$1 AND empresa_id=$2`, id, empresa)
			}
		}
	}()
	crear := func(n Activo) (Activo, error) {
		n.UnidadID = unidad
		id, err := s.Guardar(ctx, empresa, n)
		if err != nil {
			return n, err
		}
		creados = append(creados, id)
		if _, err := tx.Exec(ctx, `UPDATE activos SET reclasificacion_id=$2 WHERE id=$1`, id, r.ID); err != nil {
			return n, err
		}
		return s.Activo(ctx, empresa, id)
	}

	glosa := strings.ToUpper(fmt.Sprintf("RECLASIFICACION UNIDAD %s %s A %s", u.Numero, u.Inmueble,
		map[string]string{Existencia: "EXISTENCIAS", Inversion: "INVERSION", UsoPropio: "USO PROPIO"}[r.Hacia]))
	var op operacion
	switch {
	case r.Hacia == Existencia:
		for _, a := range comps {
			op.baja(a, Baja{Tipo: Transferencia, ReclasID: r.ID}, cfg.CtaExistencias)
		}
	case r.Desde == Existencia:
		for i, n := range r.Nuevos {
			cat, err := s.Categoria(ctx, empresa, n.CategoriaID)
			if err != nil {
				return r, contab.ValidationError{fmt.Sprintf("componente %d: elija la categoría", i+1)}
			}
			if cat.Naturaleza != naturalezaDe(r.Hacia) {
				return r, contab.ValidationError{fmt.Sprintf("componente %d: la categoría %s no corresponde a la clasificación de destino", i+1, cat.Codigo)}
			}
			base := s.Nuevo(ctx, empresa, cat.ID)
			base.Codigo, base.Descripcion, base.Componente, base.Costo = n.Codigo, n.Descripcion, n.Componente, n.Costo
			if base.Codigo == "" {
				base.Codigo = s.codigoLibre(ctx, empresa, fmt.Sprintf("%s-%s-%s", u.Inmueble, u.Numero, strings.ToUpper(n.Componente)))
			}
			if base.Descripcion == "" {
				base.Descripcion = strings.ToUpper(fmt.Sprintf("%s %s %s", n.Componente, u.Numero, u.Descripcion))
			}
			if n.VidaUtilMeses > 0 {
				base.VidaUtilMeses = n.VidaUtilMeses
			}
			if n.TasaTributaria > 0 {
				base.TasaTributaria = n.TasaTributaria
			}
			if n.Componente == Terreno {
				base.VidaUtilMeses, base.TasaTributaria = 0, 0
			}
			base.FechaAdquisicion, base.FechaInicioUso, base.CentroCosto = r.Fecha, r.Fecha, n.CentroCosto
			a, err := crear(base)
			if err != nil {
				return r, prefijo(fmt.Sprintf("componente %d: ", i+1), err)
			}
			c := a.Costo.Cents()
			op.lines = append(op.lines, contab.LineInput{Cuenta: a.CtaActivo, DH: "D", Importe: c, Glosa: a.Codigo},
				contab.LineInput{Cuenta: cfg.CtaExistencias, DH: "H", Importe: c, Glosa: a.Codigo})
		}
	default: // between 31 and 33
		for _, a := range comps {
			cat, err := s.Categoria(ctx, empresa, r.Categorias[a.ID])
			if err != nil {
				return r, contab.ValidationError{fmt.Sprintf("%s: elija la categoría de destino", a.Codigo)}
			}
			if cat.Naturaleza != naturalezaDe(r.Hacia) {
				return r, contab.ValidationError{fmt.Sprintf("%s: la categoría %s no corresponde a la clasificación de destino", a.Codigo, cat.Codigo)}
			}
			n := a
			n.ID, n.CategoriaID, n.Baja, n.Retirado, n.ComprobanteID, n.Comprobante = 0, cat.ID, nil, Parcial{}, 0, ""
			n.CtaActivo, n.CtaDepreciacion, n.CtaGasto = cat.CtaActivo, cat.CtaDepreciacion, cat.CtaGasto
			n.Codigo = s.codigoLibre(ctx, empresa, a.Codigo+"-R")
			n.FechaInicioUso = r.Fecha
			n.Costo, n.ValorResidual = a.CostoVigente(), a.ResidualVigente()
			n.DepInicialNIIF, n.DepInicialTrib = a.AcumNIIF, a.AcumTrib
			nuevo, err := crear(n)
			if err != nil {
				return r, prefijo(a.Codigo+": ", err)
			}
			c, d := a.CostoVigente().Cents(), a.AcumNIIF.Cents()
			for _, l := range []contab.LineInput{{Cuenta: nuevo.CtaActivo, DH: "D", Importe: c, Glosa: nuevo.Codigo},
				{Cuenta: a.CtaDepreciacion, DH: "D", Importe: d, Glosa: a.Codigo},
				{Cuenta: a.CtaActivo, DH: "H", Importe: c, Glosa: a.Codigo},
				{Cuenta: nuevo.CtaDepreciacion, DH: "H", Importe: d, Glosa: nuevo.Codigo}} {
				if l.Importe > 0 {
					op.lines = append(op.lines, l)
				}
			}
			op.bajas = append(op.bajas, bajaPendiente{a.ID, Baja{Tipo: Transferencia, ReclasID: r.ID, Costo: a.CostoVigente(),
				DepNIIF: a.AcumNIIF, DepTrib: a.AcumTrib}})
		}
	}
	vid, err := s.asentar(ctx, tx, empresa, usuario, cfg.Subdiario, r.Fecha, glosa, op, 0, 0)
	if err != nil {
		return r, err
	}
	if _, err := tx.Exec(ctx, `UPDATE unidad_reclasificaciones SET comprobante_id=$2 WHERE id=$1`, r.ID, nullID(vid)); err == nil {
		// each owner classifies its own share
		_, err = tx.Exec(ctx, `UPDATE unidad_cuotas SET clasificacion=$3 WHERE unidad_id=$1 AND empresa_id=$2`, unidad, empresa, r.Hacia)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		s.anularComprobante(ctx, empresa, vid)
		return r, err
	}
	creados = nil
	r.ComprobanteID = vid
	return r, nil
}

func prefijo(p string, err error) error {
	var v contab.ValidationError
	if errors.As(err, &v) {
		out := make(contab.ValidationError, len(v))
		for i, m := range v {
			out[i] = p + m
		}
		return out
	}
	return err
}

// codigoLibre is base, or base followed by a number, not yet used by an
// asset of the company.
func (s *Service) codigoLibre(ctx context.Context, empresa int, base string) string {
	base = strings.ToUpper(strings.TrimSpace(base))
	for n := 0; ; n++ {
		c := base
		if n > 0 || strings.HasSuffix(base, "-R") {
			c = fmt.Sprintf("%s%d", base, n+1)
		}
		var usado bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos WHERE empresa_id=$1 AND codigo=$2)`, empresa, c).Scan(&usado)
		if !usado {
			return c
		}
	}
}

func (s *Service) Reclasificaciones(ctx context.Context, empresa int, unidad int64) ([]Reclasificacion, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.unidad_id, r.fecha, r.desde, r.hacia, COALESCE(r.comprobante_id, 0),
			COALESCE(k.subdiario || '-' || k.numero, '')
		FROM unidad_reclasificaciones r LEFT JOIN comprobantes k ON k.id = r.comprobante_id
		WHERE r.empresa_id=$1 AND r.unidad_id=$2 ORDER BY r.fecha, r.id`, empresa, unidad)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Reclasificacion, error) {
		var r Reclasificacion
		err := row.Scan(&r.ID, &r.UnidadID, &r.Fecha, &r.Desde, &r.Hacia, &r.ComprobanteID, &r.Comprobante)
		return r, err
	})
}

// AnularReclasificacion undoes a unit's last reclassification: the assets
// it created go, the ones it transferred come back, the unit recovers its
// classification and the voucher is annulled. Nothing may have happened
// to the unit since, and no month from its own may have been computed.
func (s *Service) AnularReclasificacion(ctx context.Context, empresa int, id int64) error {
	var r Reclasificacion
	err := s.pool.QueryRow(ctx, `SELECT unidad_id, fecha, desde, COALESCE(comprobante_id, 0) FROM unidad_reclasificaciones
		WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&r.UnidadID, &r.Fecha, &r.Desde, &r.ComprobanteID)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"la reclasificación no existe"}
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
	if err := sinCalculoDesde(ctx, tx, empresa, r.Fecha, "anular la reclasificación"); err != nil {
		return err
	}
	var despues bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_reclasificaciones WHERE unidad_id=$1 AND (fecha, id) > ($2, $3))
		OR EXISTS (SELECT 1 FROM unidad_ventas WHERE unidad_id=$1 AND empresa_id=$4)
		OR EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1 AND fecha > $2)
		OR EXISTS (SELECT 1 FROM activos_retiros x JOIN activos a ON a.id = x.activo_id WHERE a.reclasificacion_id = $3)
		OR EXISTS (SELECT 1 FROM activos_bajas b JOIN activos a ON a.id = b.activo_id WHERE a.reclasificacion_id = $3)`,
		r.UnidadID, r.Fecha, id, empresa).Scan(&despues)
	if despues {
		return contab.ValidationError{"la unidad tiene movimientos posteriores a la reclasificación; anúlelos primero"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_reclasificaciones WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE unidad_cuotas SET clasificacion=$3 WHERE unidad_id=$1 AND empresa_id=$2`, r.UnidadID, empresa, r.Desde); err != nil {
		return err
	}
	if err := s.anularComprobante(ctx, empresa, r.ComprobanteID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
