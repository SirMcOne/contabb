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

// Sections of a property (Ley 27157): exclusive units, common property and
// reserved areas (air rights, future extensions: area without value).
const (
	Exclusiva = "exclusiva"
	Comun     = "comun"
	Reservada = "reservada"
)

// Classifications of a unit: real-estate inventory (20/21, not
// depreciated), investment property (31, NIC 40) or own use (33, NIC 16).
const (
	Existencia = "existencia"
	Inversion  = "inversion"
	UsoPropio  = "uso_propio"
)

// Inmueble is a building, shopping gallery or hotel.
type Inmueble struct {
	ID               int
	Codigo           string
	Nombre           string
	Direccion        string
	Ubigeo           string
	PartidaRegistral string
	Activo           bool
	Unidades         int // filled by Inmuebles
}

// Nivel is a floor: basements, floors, roof.
type Nivel struct {
	ID         int
	InmuebleID int
	Orden      int
	Codigo     string
	Nombre     string
}

// Unidad is a real-estate unit. Areas are m² and the alícuota a percent,
// both with six decimals (money.Rate).
type Unidad struct {
	ID               int64
	InmuebleID       int
	Inmueble         string
	NivelID          int
	Nivel            string
	NivelOrden       int
	Numero           string
	NumeroAnterior   string
	Descripcion      string
	Seccion          string
	Uso              string
	PartidaRegistral string
	AreaInicial      money.Rate
	Alicuota         money.Rate
	Clasificacion    string
	// area movements up to the date read
	Ampliado, Retirado, Vendido money.Rate
	VentaID                     int64 // the sale of the whole unit, if sold
	Componentes                 int
}

// SaldoArea is the area still held.
func (u Unidad) SaldoArea() money.Rate { return u.AreaInicial + u.Ampliado - u.Retirado - u.Vendido }

// Vendida tells whether the whole unit was sold.
func (u Unidad) Vendida() bool { return u.VentaID != 0 }

func (s *Service) Inmuebles(ctx context.Context, empresa int) ([]Inmueble, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.id, i.codigo, i.nombre, i.direccion, i.ubigeo, i.partida_registral, i.activo,
			(SELECT count(*) FROM unidades u WHERE u.inmueble_id = i.id)
		FROM inmuebles i WHERE i.empresa_id=$1 ORDER BY i.codigo`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Inmueble, error) {
		var i Inmueble
		err := r.Scan(&i.ID, &i.Codigo, &i.Nombre, &i.Direccion, &i.Ubigeo, &i.PartidaRegistral, &i.Activo, &i.Unidades)
		return i, err
	})
}

func (s *Service) Inmueble(ctx context.Context, empresa, id int) (Inmueble, error) {
	var i Inmueble
	err := s.pool.QueryRow(ctx, `SELECT id, codigo, nombre, direccion, ubigeo, partida_registral, activo FROM inmuebles
		WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&i.ID, &i.Codigo, &i.Nombre, &i.Direccion, &i.Ubigeo, &i.PartidaRegistral, &i.Activo)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, contab.ValidationError{"el inmueble no existe"}
	}
	return i, err
}

func (s *Service) GuardarInmueble(ctx context.Context, empresa int, i Inmueble) (int, error) {
	i.Codigo, i.Nombre = strings.ToUpper(strings.TrimSpace(i.Codigo)), strings.TrimSpace(i.Nombre)
	i.Direccion, i.Ubigeo, i.PartidaRegistral = strings.TrimSpace(i.Direccion), strings.TrimSpace(i.Ubigeo), strings.TrimSpace(i.PartidaRegistral)
	if i.Codigo == "" || i.Nombre == "" {
		return 0, contab.ValidationError{"indique el código y el nombre del inmueble"}
	}
	if i.Ubigeo != "" && len(i.Ubigeo) != 6 {
		return 0, contab.ValidationError{"el ubigeo tiene 6 dígitos"}
	}
	var err error
	if i.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO inmuebles (empresa_id, codigo, nombre, direccion, ubigeo, partida_registral, activo)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, empresa, i.Codigo, i.Nombre, i.Direccion, i.Ubigeo, i.PartidaRegistral, i.Activo).Scan(&i.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE inmuebles SET codigo=$3, nombre=$4, direccion=$5, ubigeo=$6, partida_registral=$7, activo=$8
			WHERE id=$1 AND empresa_id=$2`, i.ID, empresa, i.Codigo, i.Nombre, i.Direccion, i.Ubigeo, i.PartidaRegistral, i.Activo)
	}
	if err != nil && strings.Contains(err.Error(), "inmuebles_empresa_id_codigo_key") {
		return 0, contab.ValidationError{fmt.Sprintf("ya existe el inmueble %s", i.Codigo)}
	}
	return i.ID, err
}

func (s *Service) Niveles(ctx context.Context, empresa, inmueble int) ([]Nivel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, inmueble_id, orden, codigo, nombre FROM inmueble_niveles
		WHERE empresa_id=$1 AND inmueble_id=$2 ORDER BY orden, codigo`, empresa, inmueble)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Nivel, error) {
		var n Nivel
		err := r.Scan(&n.ID, &n.InmuebleID, &n.Orden, &n.Codigo, &n.Nombre)
		return n, err
	})
}

// GuardarNivel creates a floor of the property or, with ID, modifies it.
func (s *Service) GuardarNivel(ctx context.Context, empresa int, n Nivel) error {
	n.Codigo, n.Nombre = strings.ToUpper(strings.TrimSpace(n.Codigo)), strings.TrimSpace(n.Nombre)
	if n.Codigo == "" || n.Nombre == "" {
		return contab.ValidationError{"indique el código y el nombre del nivel (por ejemplo S1 · Sótano 1, 1 · Piso 1, AZ · Azotea)"}
	}
	if _, err := s.Inmueble(ctx, empresa, n.InmuebleID); err != nil {
		return err
	}
	var err error
	if n.ID == 0 {
		_, err = s.pool.Exec(ctx, `INSERT INTO inmueble_niveles (empresa_id, inmueble_id, orden, codigo, nombre) VALUES ($1,$2,$3,$4,$5)`,
			empresa, n.InmuebleID, n.Orden, n.Codigo, n.Nombre)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE inmueble_niveles SET orden=$4, codigo=$5, nombre=$6 WHERE id=$1 AND empresa_id=$2 AND inmueble_id=$3`,
			n.ID, empresa, n.InmuebleID, n.Orden, n.Codigo, n.Nombre)
	}
	if err != nil && strings.Contains(err.Error(), "inmueble_niveles_inmueble_id_codigo_key") {
		return contab.ValidationError{fmt.Sprintf("ya existe el nivel %s", n.Codigo)}
	}
	return err
}

func (s *Service) EliminarNivel(ctx context.Context, empresa, id int) error {
	var hay bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidades WHERE nivel_id=$1)`, id).Scan(&hay)
	if hay {
		return contab.ValidationError{"el nivel tiene unidades; no se puede eliminar"}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM inmueble_niveles WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

const unidadCols = `u.id, u.inmueble_id, i.codigo, u.nivel_id, n.codigo, n.orden, u.numero, u.numero_anterior, u.descripcion,
	u.seccion, u.uso, u.partida_registral, u.area_inicial, u.alicuota, u.clasificacion,
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'ampliacion' AND x.fecha <= $2), 0),
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'retiro' AND x.fecha <= $2), 0),
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'venta' AND x.fecha <= $2), 0),
	COALESCE((SELECT v.id FROM unidad_ventas v WHERE v.unidad_id = u.id AND v.fecha <= $2), 0),
	(SELECT count(*) FROM activos a WHERE a.unidad_id = u.id)
	FROM unidades u JOIN inmuebles i ON i.id = u.inmueble_id JOIN inmueble_niveles n ON n.id = u.nivel_id`

func scanUnidad(r pgx.Row) (Unidad, error) {
	var u Unidad
	err := r.Scan(&u.ID, &u.InmuebleID, &u.Inmueble, &u.NivelID, &u.Nivel, &u.NivelOrden, &u.Numero, &u.NumeroAnterior,
		&u.Descripcion, &u.Seccion, &u.Uso, &u.PartidaRegistral, &u.AreaInicial, &u.Alicuota, &u.Clasificacion, &u.Ampliado,
		&u.Retirado, &u.Vendido, &u.VentaID, &u.Componentes)
	return u, err
}

// siempre reads area movements without a date limit.
var siempre = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// Unidades lists a property's units by floor and number, with their area
// movements up to hasta (zero: all).
func (s *Service) Unidades(ctx context.Context, empresa, inmueble int, hasta time.Time) ([]Unidad, error) {
	if hasta.IsZero() {
		hasta = siempre
	}
	rows, err := s.pool.Query(ctx, `SELECT `+unidadCols+` WHERE u.empresa_id=$1 AND u.inmueble_id=$3
		ORDER BY n.orden, n.codigo, CASE u.seccion WHEN 'exclusiva' THEN 0 WHEN 'comun' THEN 1 ELSE 2 END, u.numero`, empresa, hasta, inmueble)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Unidad, error) { return scanUnidad(r) })
}

func (s *Service) Unidad(ctx context.Context, empresa int, id int64) (Unidad, error) {
	u, err := scanUnidad(s.pool.QueryRow(ctx, `SELECT `+unidadCols+` WHERE u.empresa_id=$1 AND u.id=$3`, empresa, siempre, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return u, contab.ValidationError{"la unidad no existe"}
	}
	return u, err
}

// GuardarUnidad validates and stores a unit. The alícuota belongs to the
// exclusive units only, and the property's alícuotas cannot exceed 100 %;
// once a unit of the property was sold with common areas absorbed, the
// alícuotas are fixed (later absorptions rest on them).
func (s *Service) GuardarUnidad(ctx context.Context, empresa int, u Unidad) (int64, error) {
	u.Numero, u.NumeroAnterior = strings.ToUpper(strings.TrimSpace(u.Numero)), strings.ToUpper(strings.TrimSpace(u.NumeroAnterior))
	u.Descripcion, u.Uso, u.PartidaRegistral = strings.TrimSpace(u.Descripcion), strings.TrimSpace(u.Uso), strings.TrimSpace(u.PartidaRegistral)
	var errs contab.ValidationError
	if u.Numero == "" || u.Descripcion == "" {
		errs = append(errs, "indique la numeración y la descripción de la unidad")
	}
	var nivelOK bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inmueble_niveles WHERE id=$1 AND inmueble_id=$2 AND empresa_id=$3)`,
		u.NivelID, u.InmuebleID, empresa).Scan(&nivelOK)
	if !nivelOK {
		errs = append(errs, "elija un nivel del inmueble")
	}
	switch u.Seccion {
	case Exclusiva:
	case Comun, Reservada:
		u.Alicuota = 0
	default:
		errs = append(errs, "elija la sección: propiedad exclusiva, bien común o zona reservada")
	}
	switch u.Clasificacion {
	case Existencia, Inversion, UsoPropio:
	default:
		errs = append(errs, "elija la clasificación: existencia (20/21), propiedad de inversión (31) o uso propio (33)")
	}
	if u.AreaInicial < 0 {
		errs = append(errs, "el área no puede ser negativa")
	}
	if u.Alicuota < 0 || u.Alicuota > cien {
		errs = append(errs, "la alícuota es un porcentaje entre 0 y 100")
	}
	var otras money.Rate
	s.pool.QueryRow(ctx, `SELECT COALESCE(sum(alicuota), 0) FROM unidades WHERE inmueble_id=$1 AND id<>$2 AND seccion='exclusiva'`,
		u.InmuebleID, u.ID).Scan(&otras)
	if otras+u.Alicuota > cien {
		errs = append(errs, fmt.Sprintf("las alícuotas del inmueble sumarían %s %% (más de 100 %%)", (otras+u.Alicuota).Display()))
	}
	if u.ID != 0 {
		prev, err := s.Unidad(ctx, empresa, u.ID)
		if err != nil {
			return 0, err
		}
		if prev.Seccion != u.Seccion && (prev.Componentes > 0 || prev.Vendida()) {
			errs = append(errs, "la unidad tiene componentes o ventas: no se puede cambiar su sección")
		}
		if prev.Clasificacion != u.Clasificacion {
			errs = append(errs, "la clasificación se cambia con la reclasificación de la unidad")
		}
		if prev.InmuebleID != u.InmuebleID {
			errs = append(errs, "la unidad no puede cambiar de inmueble")
		}
		if prev.Alicuota != u.Alicuota {
			var absorbidas bool
			s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_ventas v JOIN unidades x ON x.id = v.unidad_id
				WHERE x.inmueble_id=$1 AND v.absorbe)`, u.InmuebleID).Scan(&absorbidas)
			if absorbidas {
				errs = append(errs, "ya hay ventas que absorbieron bienes comunes: las alícuotas del inmueble no se pueden cambiar")
			}
		}
		if prev.AreaInicial != u.AreaInicial && (prev.Vendida() || prev.Retirado > 0 || prev.Vendido > 0) {
			errs = append(errs, "la unidad tiene retiros o ventas de área: su área inicial no se puede cambiar")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var err error
	if u.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO unidades (empresa_id, inmueble_id, nivel_id, numero, numero_anterior, descripcion, seccion,
				uso, partida_registral, area_inicial, alicuota, clasificacion) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
			empresa, u.InmuebleID, u.NivelID, u.Numero, u.NumeroAnterior, u.Descripcion, u.Seccion, u.Uso, u.PartidaRegistral, u.AreaInicial,
			u.Alicuota, u.Clasificacion).Scan(&u.ID)
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE unidades SET nivel_id=$3, numero=$4, numero_anterior=$5, descripcion=$6, seccion=$7, uso=$8,
				partida_registral=$9, area_inicial=$10, alicuota=$11 WHERE id=$1 AND empresa_id=$2`,
			u.ID, empresa, u.NivelID, u.Numero, u.NumeroAnterior, u.Descripcion, u.Seccion, u.Uso, u.PartidaRegistral, u.AreaInicial, u.Alicuota)
	}
	if err != nil && strings.Contains(err.Error(), "unidades_inmueble_id_numero_key") {
		return 0, contab.ValidationError{fmt.Sprintf("ya existe la unidad %s en el inmueble", u.Numero)}
	}
	return u.ID, err
}

func (s *Service) EliminarUnidad(ctx context.Context, empresa int, id int64) error {
	var hay bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos WHERE unidad_id=$1) OR EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1)
		OR EXISTS (SELECT 1 FROM unidad_ventas WHERE unidad_id=$1) OR EXISTS (SELECT 1 FROM unidad_reclasificaciones WHERE unidad_id=$1)`,
		id).Scan(&hay)
	if hay {
		return contab.ValidationError{"la unidad tiene componentes o movimientos; no se puede eliminar"}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM unidades WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// Area is an area movement of a unit.
type Area struct {
	ID            int64
	UnidadID      int64
	Fecha         time.Time
	Tipo          string // ampliacion, retiro or venta
	Area          money.Rate
	Glosa         string
	VentaID       int64
	ComprobanteID int64
	Comprobante   string
}

// Kinds of area movement.
const (
	Ampliacion = "ampliacion"
	RetiroArea = "retiro"
	VentaArea  = "venta"
)

func (s *Service) Areas(ctx context.Context, empresa int, unidad int64) ([]Area, error) {
	rows, err := s.pool.Query(ctx, `SELECT x.id, x.unidad_id, x.fecha, x.tipo, x.area, x.glosa, COALESCE(x.venta_id, 0),
			COALESCE(r.comprobante_id, v.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, '')
		FROM unidad_areas x
		LEFT JOIN LATERAL (SELECT comprobante_id FROM activos_retiros WHERE area_id = x.id LIMIT 1) r ON true
		LEFT JOIN unidad_ventas v ON v.id = x.venta_id
		LEFT JOIN comprobantes k ON k.id = COALESCE(r.comprobante_id, v.comprobante_id)
		WHERE x.empresa_id=$1 AND x.unidad_id=$2 ORDER BY x.fecha, x.id`, empresa, unidad)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Area, error) {
		var a Area
		err := r.Scan(&a.ID, &a.UnidadID, &a.Fecha, &a.Tipo, &a.Area, &a.Glosa, &a.VentaID, &a.ComprobanteID, &a.Comprobante)
		return a, err
	})
}

// MoverArea records an extension, or the retirement or sale of part of a
// unit's area. A retirement or partial sale also retires the same share of
// each of the unit's components (cost and accumulated depreciation), with
// one voucher; an extension only adds area: its cost is a new component
// registered as an asset of the unit. Selling the whole unit is VenderUnidad.
func (s *Service) MoverArea(ctx context.Context, empresa, usuario int, unidad int64, m Area) (Area, error) {
	u, err := s.Unidad(ctx, empresa, unidad)
	if err != nil {
		return m, err
	}
	m.Glosa = strings.ToUpper(strings.TrimSpace(m.Glosa))
	var errs contab.ValidationError
	if u.Vendida() {
		errs = append(errs, "la unidad fue vendida")
	}
	if m.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if m.Area <= 0 {
		errs = append(errs, "el área debe ser mayor que cero")
	}
	switch m.Tipo {
	case Ampliacion:
	case RetiroArea, VentaArea:
		if m.Area >= u.SaldoArea() {
			errs = append(errs, fmt.Sprintf("el área supera o iguala el saldo de %s m²: para retirar la unidad completa regístrela como venta "+
				"de la unidad o dé de baja sus componentes", u.SaldoArea().Display()))
		}
	default:
		errs = append(errs, "tipo de movimiento de área inválido")
	}
	if len(errs) > 0 {
		return m, errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return m, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return m, err
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1 AND fecha > $2)`, unidad, m.Fecha).Scan(&posterior)
	if posterior {
		return m, contab.ValidationError{"la unidad tiene movimientos de área posteriores a esa fecha"}
	}
	if m.Glosa == "" {
		m.Glosa = strings.ToUpper(fmt.Sprintf("%s DE %s M2 UNIDAD %s %s", map[string]string{Ampliacion: "AMPLIACION", RetiroArea: "RETIRO",
			VentaArea: "VENTA"}[m.Tipo], m.Area.Display(), u.Numero, u.Inmueble))
	}
	if err := tx.QueryRow(ctx, `INSERT INTO unidad_areas (empresa_id, unidad_id, fecha, tipo, area, glosa) VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id`, empresa, unidad, m.Fecha, m.Tipo, m.Area, recortar(m.Glosa, 60)).Scan(&m.ID); err != nil {
		return m, err
	}
	if m.Tipo != Ampliacion {
		cfg, err := s.Config(ctx, empresa)
		if err != nil {
			return m, err
		}
		tipo, cuenta := Castigo, cfg.CtaBajaCastigo
		if m.Tipo == VentaArea {
			tipo, cuenta = Venta, cfg.CtaBajaVenta
		}
		comps, err := s.Activos(ctx, empresa, m.Fecha.Year(), int(m.Fecha.Month()), Filtro{UnidadID: unidad})
		if err != nil {
			return m, err
		}
		pct := proporcion(m.Area, u.SaldoArea())
		var op operacion
		for _, c := range comps {
			a, err := s.Activo(ctx, empresa, c.ID)
			if err != nil {
				return m, err
			}
			if a.CostoVigente() <= 0 {
				continue
			}
			if cfg.Subdiario == "" || cuenta == "" {
				return m, contab.ValidationError{"configure el subdiario y las cuentas de bajas de activos fijos"}
			}
			if err := fechaDeRetiro(ctx, tx, empresa, a, m.Fecha, "el retiro de área"); err != nil {
				return m, err
			}
			op.parcial(a, Retiro{Fecha: m.Fecha, Tipo: tipo, Porcentaje: pct}, cuenta)
		}
		if m.ComprobanteID, err = s.asentar(ctx, tx, empresa, usuario, cfg.Subdiario, m.Fecha, m.Glosa, op, 0, m.ID); err != nil {
			return m, err
		}
	}
	return m, tx.Commit(ctx)
}

// AnularArea undoes a unit's last area movement and the retirements it
// made, while no month from its own has been computed.
func (s *Service) AnularArea(ctx context.Context, empresa int, id int64) error {
	var m Area
	err := s.pool.QueryRow(ctx, `SELECT unidad_id, fecha, COALESCE(venta_id, 0),
			COALESCE((SELECT comprobante_id FROM activos_retiros WHERE area_id = x.id LIMIT 1), 0)
		FROM unidad_areas x WHERE id=$1 AND empresa_id=$2`, id, empresa).Scan(&m.UnidadID, &m.Fecha, &m.VentaID, &m.ComprobanteID)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"el movimiento de área no existe"}
	}
	if err != nil {
		return err
	}
	if m.VentaID != 0 {
		return contab.ValidationError{"el movimiento es la venta de la unidad; anule la venta"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, empresa); err != nil {
		return err
	}
	if m.ComprobanteID != 0 {
		if err := sinCalculoDesde(ctx, tx, empresa, m.Fecha, "anular el movimiento de área"); err != nil {
			return err
		}
	}
	var posterior bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1 AND (fecha, id) > ($2, $3))
			OR EXISTS (SELECT 1 FROM activos_retiros r JOIN activos a ON a.id = r.activo_id
				WHERE a.unidad_id = $1 AND r.fecha >= $2 AND r.area_id IS DISTINCT FROM $3)
			OR EXISTS (SELECT 1 FROM activos_bajas b JOIN activos a ON a.id = b.activo_id WHERE a.unidad_id = $1 AND b.fecha >= $2)`,
		m.UnidadID, m.Fecha, id).Scan(&posterior)
	if posterior {
		return contab.ValidationError{"solo se puede anular el último movimiento de la unidad, sin retiros ni bajas posteriores"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_areas WHERE id=$1 AND empresa_id=$2`, id, empresa); err != nil {
		return err
	}
	if err := s.anularComprobante(ctx, empresa, m.ComprobanteID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
