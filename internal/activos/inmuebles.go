package activos

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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
	// the share of the company that reads the unit: its classification,
	// percentage and role (empty when it has none)
	Clasificacion string
	Porcentaje    money.Rate
	Rol           string
	// area movements up to the date read
	Ampliado, Retirado, Vendido money.Rate
	VentaID                     int64 // the company's sale of its share, if sold
	VendidaTotal                bool  // every owner sold its share
	Componentes                 int
	Cuotas                      []Cuota // filled by Unidad
}

// Roles of a company in a unit.
const (
	Propietaria    = "propietaria"    // owns a share: depreciates it and invoices the rent
	Administradora = "administradora" // manages it: invoices services, depreciates only its own equipment
)

// Cuota is a company's share in a property or a unit.
type Cuota struct {
	EmpresaID     int
	Empresa       string // code and name
	Porcentaje    money.Rate
	Rol           string
	Clasificacion string // units only
}

// SaldoArea is the area still held.
func (u Unidad) SaldoArea() money.Rate { return u.AreaInicial + u.Ampliado - u.Retirado - u.Vendido }

// Vendida tells whether the company that reads the unit sold its share.
func (u Unidad) Vendida() bool { return u.VentaID != 0 }

// Copropiedad tells whether the unit has more than one owner.
func (u Unidad) Copropiedad() bool {
	n := 0
	for _, c := range u.Cuotas {
		if c.Rol == Propietaria {
			n++
		}
	}
	return n > 1
}

func (s *Service) Inmuebles(ctx context.Context, empresa int) ([]Inmueble, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.id, i.codigo, i.nombre, i.direccion, i.ubigeo, i.partida_registral, i.activo,
			(SELECT count(*) FROM unidades u WHERE u.inmueble_id = i.id)
		FROM inmuebles i WHERE i.empresa_id=$1 OR EXISTS (SELECT 1 FROM inmueble_cuotas c WHERE c.inmueble_id = i.id AND c.empresa_id = $1)
			OR EXISTS (SELECT 1 FROM unidad_cuotas q JOIN unidades u ON u.id = q.unidad_id WHERE u.inmueble_id = i.id AND q.empresa_id = $1)
		ORDER BY i.codigo`, empresa)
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
	// the property belongs to the licence: any of its companies reads it
	err := s.pool.QueryRow(ctx, `SELECT id, codigo, nombre, direccion, ubigeo, partida_registral, activo FROM inmuebles
		WHERE id=$1`, id).Scan(&i.ID, &i.Codigo, &i.Nombre, &i.Direccion, &i.Ubigeo, &i.PartidaRegistral, &i.Activo)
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
		// the company that registers it owns it whole until the shares change
		err = s.pool.QueryRow(ctx, `INSERT INTO inmuebles (empresa_id, codigo, nombre, direccion, ubigeo, partida_registral, activo)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, empresa, i.Codigo, i.Nombre, i.Direccion, i.Ubigeo, i.PartidaRegistral, i.Activo).Scan(&i.ID)
		if err == nil {
			_, err = s.pool.Exec(ctx, `INSERT INTO inmueble_cuotas (inmueble_id, empresa_id, porcentaje, rol) VALUES ($1,$2,100,'propietaria')`,
				i.ID, empresa)
		}
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE inmuebles SET codigo=$2, nombre=$3, direccion=$4, ubigeo=$5, partida_registral=$6, activo=$7
			WHERE id=$1`, i.ID, i.Codigo, i.Nombre, i.Direccion, i.Ubigeo, i.PartidaRegistral, i.Activo)
	}
	if err != nil && strings.Contains(err.Error(), "inmuebles_licencia_codigo_key") {
		return 0, contab.ValidationError{fmt.Sprintf("ya existe el inmueble %s", i.Codigo)}
	}
	return i.ID, err
}

func (s *Service) Niveles(ctx context.Context, empresa, inmueble int) ([]Nivel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, inmueble_id, orden, codigo, nombre FROM inmueble_niveles
		WHERE inmueble_id=$1 ORDER BY orden, codigo`, inmueble)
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
		_, err = s.pool.Exec(ctx, `UPDATE inmueble_niveles SET orden=$3, codigo=$4, nombre=$5 WHERE id=$1 AND inmueble_id=$2`,
			n.ID, n.InmuebleID, n.Orden, n.Codigo, n.Nombre)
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
	_, err := s.pool.Exec(ctx, `DELETE FROM inmueble_niveles WHERE id=$1`, id)
	return err
}

const unidadCols = `u.id, u.inmueble_id, i.codigo, u.nivel_id, n.codigo, n.orden, u.numero, u.numero_anterior, u.descripcion,
	u.seccion, u.uso, u.partida_registral, u.area_inicial, u.alicuota, COALESCE(cq.clasificacion, ''), COALESCE(cq.porcentaje, 0),
	COALESCE(cq.rol, ''),
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'ampliacion' AND x.fecha <= $2), 0),
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'retiro' AND x.fecha <= $2), 0),
	COALESCE((SELECT sum(x.area) FROM unidad_areas x WHERE x.unidad_id = u.id AND x.tipo = 'venta' AND x.fecha <= $2), 0),
	COALESCE((SELECT v.id FROM unidad_ventas v WHERE v.unidad_id = u.id AND v.empresa_id = $1 AND v.fecha <= $2), 0),
	EXISTS (SELECT 1 FROM unidad_cuotas p WHERE p.unidad_id = u.id AND p.rol = 'propietaria') AND
		NOT EXISTS (SELECT 1 FROM unidad_cuotas p WHERE p.unidad_id = u.id AND p.rol = 'propietaria' AND NOT EXISTS (
			SELECT 1 FROM unidad_ventas w WHERE w.unidad_id = u.id AND w.empresa_id = p.empresa_id AND w.fecha <= $2)),
	(SELECT count(*) FROM activos a WHERE a.unidad_id = u.id)
	FROM unidades u JOIN inmuebles i ON i.id = u.inmueble_id JOIN inmueble_niveles n ON n.id = u.nivel_id
	LEFT JOIN unidad_cuotas cq ON cq.unidad_id = u.id AND cq.empresa_id = $1`

func scanUnidad(r pgx.Row) (Unidad, error) {
	var u Unidad
	err := r.Scan(&u.ID, &u.InmuebleID, &u.Inmueble, &u.NivelID, &u.Nivel, &u.NivelOrden, &u.Numero, &u.NumeroAnterior,
		&u.Descripcion, &u.Seccion, &u.Uso, &u.PartidaRegistral, &u.AreaInicial, &u.Alicuota, &u.Clasificacion, &u.Porcentaje, &u.Rol,
		&u.Ampliado, &u.Retirado, &u.Vendido, &u.VentaID, &u.VendidaTotal, &u.Componentes)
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
	rows, err := s.pool.Query(ctx, `SELECT `+unidadCols+` WHERE u.inmueble_id=$3
		ORDER BY n.orden, n.codigo, CASE u.seccion WHEN 'exclusiva' THEN 0 WHEN 'comun' THEN 1 ELSE 2 END, u.numero`, empresa, hasta, inmueble)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Unidad, error) { return scanUnidad(r) })
}

func (s *Service) Unidad(ctx context.Context, empresa int, id int64) (Unidad, error) {
	u, err := scanUnidad(s.pool.QueryRow(ctx, `SELECT `+unidadCols+` WHERE u.id=$3`, empresa, siempre, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return u, contab.ValidationError{"la unidad no existe"}
	}
	if err != nil {
		return u, err
	}
	u.Cuotas, err = s.CuotasUnidad(ctx, id)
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
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inmueble_niveles WHERE id=$1 AND inmueble_id=$2)`,
		u.NivelID, u.InmuebleID).Scan(&nivelOK)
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
		var vendida bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_ventas WHERE unidad_id=$1)`, u.ID).Scan(&vendida)
		if prev.Seccion != u.Seccion && (prev.Componentes > 0 || vendida) {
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
		if prev.AreaInicial != u.AreaInicial && (vendida || prev.Retirado > 0 || prev.Vendido > 0) {
			errs = append(errs, "la unidad tiene retiros o ventas de área: su área inicial no se puede cambiar")
		}
	}
	if len(errs) > 0 {
		return 0, errs
	}
	var err error
	if u.ID == 0 {
		err = s.pool.QueryRow(ctx, `INSERT INTO unidades (empresa_id, inmueble_id, nivel_id, numero, numero_anterior, descripcion, seccion,
				uso, partida_registral, area_inicial, alicuota) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
			empresa, u.InmuebleID, u.NivelID, u.Numero, u.NumeroAnterior, u.Descripcion, u.Seccion, u.Uso, u.PartidaRegistral, u.AreaInicial,
			u.Alicuota).Scan(&u.ID)
		// the shares come from the property's defaults; without them the
		// company that registers it owns it whole
		if err == nil {
			var tag pgconn.CommandTag
			tag, err = s.pool.Exec(ctx, `INSERT INTO unidad_cuotas (unidad_id, empresa_id, porcentaje, rol, clasificacion)
				SELECT $1, empresa_id, porcentaje, rol, $3 FROM inmueble_cuotas WHERE inmueble_id = $2`, u.ID, u.InmuebleID, u.Clasificacion)
			if err == nil && tag.RowsAffected() == 0 {
				_, err = s.pool.Exec(ctx, `INSERT INTO unidad_cuotas (unidad_id, empresa_id, porcentaje, rol, clasificacion)
					VALUES ($1,$2,100,'propietaria',$3)`, u.ID, empresa, u.Clasificacion)
			}
		}
	} else {
		_, err = s.pool.Exec(ctx, `UPDATE unidades SET nivel_id=$2, numero=$3, numero_anterior=$4, descripcion=$5, seccion=$6, uso=$7,
				partida_registral=$8, area_inicial=$9, alicuota=$10 WHERE id=$1`,
			u.ID, u.NivelID, u.Numero, u.NumeroAnterior, u.Descripcion, u.Seccion, u.Uso, u.PartidaRegistral, u.AreaInicial, u.Alicuota)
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
	_, err := s.pool.Exec(ctx, `DELETE FROM unidades WHERE id=$1`, id)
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
		WHERE x.unidad_id=$1 ORDER BY x.fecha, x.id`, unidad)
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
// unit's area. The area is physical, common to all the owners: a
// retirement or partial sale also retires the same share of each owner's
// components of the unit (cost and accumulated depreciation), with one
// voucher in each owner's books; an extension only adds area: its cost is
// a new component registered as an asset of the unit. Selling the whole
// unit is VenderUnidad.
func (s *Service) MoverArea(ctx context.Context, empresa, usuario int, unidad int64, m Area) (Area, error) {
	u, err := s.Unidad(ctx, empresa, unidad)
	if err != nil {
		return m, err
	}
	m.Glosa = strings.ToUpper(strings.TrimSpace(m.Glosa))
	var errs contab.ValidationError
	if u.VendidaTotal {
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
	empresas := empresasDe(u, empresa)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return m, err
	}
	defer tx.Rollback(ctx)
	if err := bloquear(ctx, tx, empresas); err != nil {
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
		tipo := Castigo
		if m.Tipo == VentaArea {
			tipo = Venta
		}
		pct := proporcion(m.Area, u.SaldoArea())
		var asientos []int64
		var asentados []int
		fallo := func(err error) (Area, error) {
			for i, vid := range asientos {
				s.anularComprobante(context.WithoutCancel(ctx), asentados[i], vid)
			}
			return m, err
		}
		for _, e := range empresas {
			cfg, err := s.Config(ctx, e)
			if err != nil {
				return fallo(err)
			}
			comps, err := s.componentes(ctx, e, unidad, m.Fecha)
			if err != nil {
				return fallo(err)
			}
			var op operacion
			for _, a := range comps {
				if a.CostoVigente() <= 0 {
					continue
				}
				cuenta := cfg.contraBaja(a, tipo)
				if cfg.Subdiario == "" || cuenta == "" {
					return fallo(contab.ValidationError{"configure el subdiario y las cuentas de bajas de activos fijos de cada empresa copropietaria"})
				}
				if err := fechaDeRetiro(ctx, tx, e, a, m.Fecha, "el retiro de área"); err != nil {
					return fallo(err)
				}
				op.parcial(a, Retiro{Fecha: m.Fecha, Tipo: tipo, Porcentaje: pct}, cuenta)
			}
			if len(op.retiros) == 0 {
				continue
			}
			vid, err := s.asentar(ctx, tx, e, usuario, cfg.Subdiario, m.Fecha, m.Glosa, op, 0, m.ID)
			if err != nil {
				return fallo(err)
			}
			asientos, asentados = append(asientos, vid), append(asentados, e)
			if e == empresa {
				m.ComprobanteID = vid
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return fallo(err)
		}
		return m, nil
	}
	return m, tx.Commit(ctx)
}

// empresasDe are the companies whose books a physical operation on a unit
// touches: its owners, and the company acting even if it only manages it
// (its own equipment).
func empresasDe(u Unidad, empresa int) []int {
	out := []int{empresa}
	for _, c := range u.Cuotas {
		if c.EmpresaID != empresa && c.Rol == Propietaria {
			out = append(out, c.EmpresaID)
		}
	}
	return out
}

// bloquear takes the disposal lock of every company involved, in order.
func bloquear(ctx context.Context, tx pgx.Tx, empresas []int) error {
	orden := append([]int{}, empresas...)
	sort.Ints(orden)
	for _, e := range orden {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7101, $1)`, e); err != nil {
			return err
		}
	}
	return nil
}

// AnularArea undoes a unit's last area movement and the retirements it
// made in every owner's books, while no month from its own has been
// computed in any of them.
func (s *Service) AnularArea(ctx context.Context, empresa int, id int64) error {
	var m Area
	err := s.pool.QueryRow(ctx, `SELECT unidad_id, fecha, COALESCE(venta_id, 0) FROM unidad_areas x WHERE id=$1`, id).Scan(&m.UnidadID,
		&m.Fecha, &m.VentaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"el movimiento de área no existe"}
	}
	if err != nil {
		return err
	}
	if m.VentaID != 0 {
		return contab.ValidationError{"el movimiento es la venta de la unidad; anule la venta"}
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT empresa_id, COALESCE(comprobante_id, 0) FROM activos_retiros WHERE area_id=$1`, id)
	if err != nil {
		return err
	}
	type asiento struct {
		Empresa int
		ID      int64
	}
	asientos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[asiento])
	if err != nil {
		return err
	}
	empresas := []int{empresa}
	for _, a := range asientos {
		if a.Empresa != empresa {
			empresas = append(empresas, a.Empresa)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := bloquear(ctx, tx, empresas); err != nil {
		return err
	}
	for _, a := range asientos {
		if err := sinCalculoDesde(ctx, tx, a.Empresa, m.Fecha, "anular el movimiento de área"); err != nil {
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
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_areas WHERE id=$1`, id); err != nil {
		return err
	}
	for _, a := range asientos {
		if err := s.anularComprobante(ctx, a.Empresa, a.ID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
