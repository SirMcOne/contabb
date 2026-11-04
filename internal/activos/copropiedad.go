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

// Empresa is a company of the licence.
type Empresa struct {
	ID             int
	Codigo, Nombre string
}

// EmpresasLicencia lists the licence's active companies.
func (s *Service) EmpresasLicencia(ctx context.Context) ([]Empresa, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, codigo, nombre FROM empresas WHERE activo ORDER BY codigo`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Empresa])
}

func (s *Service) cuotas(ctx context.Context, tabla, col string, id int64) ([]Cuota, error) {
	clasif := "''"
	if tabla == "unidad_cuotas" {
		clasif = "c.clasificacion"
	}
	rows, err := s.pool.Query(ctx, `SELECT c.empresa_id, e.codigo || ' · ' || e.nombre, c.porcentaje, c.rol, `+clasif+`
		FROM `+tabla+` c JOIN empresas e ON e.id = c.empresa_id WHERE c.`+col+` = $1
		ORDER BY c.rol DESC, c.porcentaje DESC, e.codigo`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Cuota, error) {
		var c Cuota
		err := r.Scan(&c.EmpresaID, &c.Empresa, &c.Porcentaje, &c.Rol, &c.Clasificacion)
		return c, err
	})
}

// CuotasInmueble are a property's default shares.
func (s *Service) CuotasInmueble(ctx context.Context, inmueble int) ([]Cuota, error) {
	return s.cuotas(ctx, "inmueble_cuotas", "inmueble_id", int64(inmueble))
}

// CuotasUnidad are a unit's shares.
func (s *Service) CuotasUnidad(ctx context.Context, unidad int64) ([]Cuota, error) {
	return s.cuotas(ctx, "unidad_cuotas", "unidad_id", unidad)
}

// validarCuotas checks a set of shares: companies of the licence, each
// once; the owners add up to 100 % and a manager owns nothing.
func (s *Service) validarCuotas(ctx context.Context, cuotas []Cuota) contab.ValidationError {
	var errs contab.ValidationError
	vistas := map[int]bool{}
	var suma money.Rate
	propietarias := 0
	for i := range cuotas {
		c := &cuotas[i]
		var existe bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM empresas WHERE id=$1)`, c.EmpresaID).Scan(&existe)
		switch {
		case !existe:
			errs = append(errs, "elija empresas de la licencia")
		case vistas[c.EmpresaID]:
			errs = append(errs, "una empresa aparece dos veces")
		}
		vistas[c.EmpresaID] = true
		switch c.Rol {
		case Propietaria:
			if c.Porcentaje <= 0 || c.Porcentaje > cien {
				errs = append(errs, "la cuota de cada propietaria es un porcentaje mayor que 0 y hasta 100")
			}
			suma += c.Porcentaje
			propietarias++
		case Administradora:
			c.Porcentaje = 0
		default:
			errs = append(errs, "el rol es propietaria o administradora")
		}
	}
	if propietarias == 0 {
		errs = append(errs, "indique al menos una empresa propietaria")
	} else if suma != cien {
		errs = append(errs, fmt.Sprintf("las cuotas de las propietarias suman %s %%; deben sumar 100 %%", suma.Display()))
	}
	return errs
}

// GuardarCuotasInmueble sets a property's default shares, copied to each
// unit created afterwards.
func (s *Service) GuardarCuotasInmueble(ctx context.Context, inmueble int, cuotas []Cuota) error {
	if errs := s.validarCuotas(ctx, cuotas); len(errs) > 0 {
		return errs
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM inmueble_cuotas WHERE inmueble_id=$1`, inmueble); err != nil {
		return err
	}
	for _, c := range cuotas {
		if _, err := tx.Exec(ctx, `INSERT INTO inmueble_cuotas (inmueble_id, empresa_id, porcentaje, rol) VALUES ($1,$2,$3,$4)`,
			inmueble, c.EmpresaID, c.Porcentaje, c.Rol); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// GuardarCuotasUnidad sets a unit's shares. Once any owner has
// depreciated, sold or reclassified its part, the owners and their
// percentages are fixed: a change goes through TransferirCuota (managers
// can still be added or removed). A company keeps its classification.
func (s *Service) GuardarCuotasUnidad(ctx context.Context, unidad int64, cuotas []Cuota) error {
	if errs := s.validarCuotas(ctx, cuotas); len(errs) > 0 {
		return errs
	}
	prev, err := s.CuotasUnidad(ctx, unidad)
	if err != nil {
		return err
	}
	clasif := map[int]string{}
	for _, c := range prev {
		clasif[c.EmpresaID] = c.Clasificacion
	}
	var fija bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos a WHERE a.unidad_id=$1 AND (EXISTS (SELECT 1 FROM activos_depreciacion d
			WHERE d.activo_id = a.id) OR EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id)))
		OR EXISTS (SELECT 1 FROM unidad_ventas WHERE unidad_id=$1) OR EXISTS (SELECT 1 FROM unidad_reclasificaciones WHERE unidad_id=$1)`,
		unidad).Scan(&fija)
	if fija && !mismasPropietarias(prev, cuotas) {
		return contab.ValidationError{"la unidad ya tiene depreciación, ventas o reclasificaciones: las cuotas de las propietarias solo " +
			"cambian con una transferencia de cuota"}
	}
	for _, c := range prev {
		var tiene bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos WHERE unidad_id=$1 AND empresa_id=$2)`, unidad, c.EmpresaID).Scan(&tiene)
		if tiene && !contiene(cuotas, c.EmpresaID) {
			return contab.ValidationError{fmt.Sprintf("%s tiene componentes en la unidad: no se puede quitar", c.Empresa)}
		}
	}
	var base string
	if len(prev) > 0 {
		base = prev[0].Clasificacion
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_cuotas WHERE unidad_id=$1`, unidad); err != nil {
		return err
	}
	for _, c := range cuotas {
		cl := clasif[c.EmpresaID]
		if cl == "" {
			cl = base
		}
		if cl == "" {
			cl = Inversion
		}
		if _, err := tx.Exec(ctx, `INSERT INTO unidad_cuotas (unidad_id, empresa_id, porcentaje, rol, clasificacion) VALUES ($1,$2,$3,$4,$5)`,
			unidad, c.EmpresaID, c.Porcentaje, c.Rol, cl); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func mismasPropietarias(a, b []Cuota) bool {
	m := map[int]money.Rate{}
	for _, c := range a {
		if c.Rol == Propietaria {
			m[c.EmpresaID] = c.Porcentaje
		}
	}
	n := 0
	for _, c := range b {
		if c.Rol != Propietaria {
			continue
		}
		n++
		if p, ok := m[c.EmpresaID]; !ok || p != c.Porcentaje {
			return false
		}
	}
	return n == len(m)
}

func contiene(cuotas []Cuota, empresa int) bool {
	for _, c := range cuotas {
		if c.EmpresaID == empresa {
			return true
		}
	}
	return false
}

// RegistrarComponente registers a component of a unit. In a co-owned unit
// an owner's component is created in every owner, each with its share of
// the cost (the last takes the rounding) under the category with the same
// code in that company, so each depreciates and declares only its part; a
// manager registers its own equipment, whole, in its own books. It
// returns the asset of the company acting.
func (s *Service) RegistrarComponente(ctx context.Context, empresa int, a Activo) (int64, error) {
	if a.UnidadID == 0 || a.ID != 0 {
		return s.Guardar(ctx, empresa, a)
	}
	u, err := s.Unidad(ctx, empresa, a.UnidadID)
	if err != nil {
		return 0, err
	}
	if u.Rol == "" {
		return 0, contab.ValidationError{"la empresa no tiene cuota ni administra la unidad " + u.Numero}
	}
	if u.Rol == Administradora || !u.Copropiedad() {
		return s.Guardar(ctx, empresa, a)
	}
	cat, err := s.Categoria(ctx, empresa, a.CategoriaID)
	if err != nil {
		return 0, err
	}
	var propietarias []Cuota
	for _, c := range u.Cuotas {
		if c.Rol == Propietaria {
			propietarias = append(propietarias, c)
		}
	}
	// the categories of the other owners, checked before creating anything
	cats := map[int]Categoria{empresa: cat}
	var faltan []string
	for _, c := range propietarias {
		if c.EmpresaID == empresa {
			continue
		}
		var id int
		err := s.pool.QueryRow(ctx, `SELECT id FROM activo_categorias WHERE empresa_id=$1 AND codigo=$2`, c.EmpresaID, cat.Codigo).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			faltan = append(faltan, c.Empresa)
			continue
		}
		if err != nil {
			return 0, err
		}
		if cats[c.EmpresaID], err = s.Categoria(ctx, c.EmpresaID, id); err != nil {
			return 0, err
		}
	}
	if len(faltan) > 0 {
		return 0, contab.ValidationError{fmt.Sprintf("la unidad es copropiedad: cree la categoría %s en %s", cat.Codigo, strings.Join(faltan, ", "))}
	}
	var creados []int64
	fallo := func(err error) (int64, error) {
		for i, id := range creados {
			s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM activos WHERE id=$1 AND empresa_id=$2`, id, propietarias[i].EmpresaID)
		}
		return 0, err
	}
	var propio int64
	var costo, residual, depN, depT money.Precise
	for i, c := range propietarias {
		n := a
		k := cats[c.EmpresaID]
		n.CategoriaID, n.CtaActivo, n.CtaDepreciacion, n.CtaGasto = k.ID, k.CtaActivo, k.CtaDepreciacion, k.CtaGasto
		if c.EmpresaID == empresa {
			n.CtaActivo, n.CtaDepreciacion, n.CtaGasto = a.CtaActivo, a.CtaDepreciacion, a.CtaGasto
		} else {
			// cost centers and the acquisition voucher are the acting company's own
			n.CentroCosto, n.Centros, n.ComprobanteID = "", nil, 0
		}
		if i == len(propietarias)-1 {
			n.Costo, n.ValorResidual, n.DepInicialNIIF, n.DepInicialTrib = a.Costo-costo, a.ValorResidual-residual, a.DepInicialNIIF-depN,
				a.DepInicialTrib-depT
		} else {
			n.Costo, n.ValorResidual = porcion(a.Costo, c.Porcentaje), porcion(a.ValorResidual, c.Porcentaje)
			n.DepInicialNIIF, n.DepInicialTrib = porcion(a.DepInicialNIIF, c.Porcentaje), porcion(a.DepInicialTrib, c.Porcentaje)
		}
		costo, residual, depN, depT = costo+n.Costo, residual+n.ValorResidual, depN+n.DepInicialNIIF, depT+n.DepInicialTrib
		id, err := s.Guardar(ctx, c.EmpresaID, n)
		if err != nil {
			return fallo(prefijo(c.Empresa+": ", err))
		}
		creados = append(creados, id)
		if c.EmpresaID == empresa {
			propio = id
		}
	}
	return propio, nil
}

// Hermanos are the assets of the other owners for the same component of a
// unit (same unit and code).
func (s *Service) Hermanos(ctx context.Context, a Activo) ([]Activo, error) {
	if a.UnidadID == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id, empresa_id FROM activos WHERE unidad_id=$1 AND codigo=$2 AND id<>$3 ORDER BY empresa_id`,
		a.UnidadID, a.Codigo, a.ID)
	if err != nil {
		return nil, err
	}
	type par struct {
		ID      int64
		Empresa int
	}
	pares, err := pgx.CollectRows(rows, pgx.RowToStructByPos[par])
	if err != nil {
		return nil, err
	}
	var out []Activo
	for _, p := range pares {
		h, err := s.Activo(ctx, p.Empresa, p.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// TransferenciaCuota moves a share of a unit between companies of the group.
type TransferenciaCuota struct {
	ID            int64
	UnidadID      int64
	Desde, Hacia  int
	DesdeNombre   string
	HaciaNombre   string
	Porcentaje    money.Rate // points of the unit
	Fecha         time.Time
	Precio        money.Amount
	ComprobanteID int64
	Comprobante   string
}

// TransferirCuota moves t.Porcentaje points of a unit from one owner to
// another company of the group at a price: the seller retires that part
// of each of its components at book value against its net cost account
// (one voucher in its books; the sale is invoiced apart), and the buyer
// registers it as new assets of its own at the price, split in proportion
// to the cost retired, depreciating from that month with its category's
// life and rate (the purchase is recorded with the supplier's invoice).
// The shares change accordingly.
func (s *Service) TransferirCuota(ctx context.Context, usuario int, t TransferenciaCuota) (TransferenciaCuota, error) {
	u, err := s.Unidad(ctx, t.Desde, t.UnidadID)
	if err != nil {
		return t, err
	}
	var errs contab.ValidationError
	var desde, hacia *Cuota
	for i := range u.Cuotas {
		switch u.Cuotas[i].EmpresaID {
		case t.Desde:
			desde = &u.Cuotas[i]
		case t.Hacia:
			hacia = &u.Cuotas[i]
		}
	}
	switch {
	case desde == nil || desde.Rol != Propietaria:
		errs = append(errs, "la empresa que transfiere debe ser propietaria de la unidad")
	case t.Porcentaje <= 0 || t.Porcentaje > desde.Porcentaje:
		errs = append(errs, fmt.Sprintf("la cuota a transferir debe ser mayor que 0 y hasta %s %%", desde.Porcentaje.Display()))
	}
	if t.Hacia == t.Desde {
		errs = append(errs, "elija otra empresa como adquirente")
	}
	var existe bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM empresas WHERE id=$1)`, t.Hacia).Scan(&existe)
	if !existe {
		errs = append(errs, "la empresa adquirente no existe en la licencia")
	}
	if t.Fecha.IsZero() {
		errs = append(errs, "indique la fecha")
	}
	if t.Precio <= 0 {
		errs = append(errs, "indique el precio de la cuota transferida")
	}
	if u.VendidaTotal {
		errs = append(errs, "la unidad fue vendida")
	}
	if len(errs) > 0 {
		return t, errs
	}
	cfg, err := s.Config(ctx, t.Desde)
	if err != nil {
		return t, err
	}
	comps, err := s.componentes(ctx, t.Desde, t.UnidadID, t.Fecha)
	if err != nil {
		return t, err
	}
	// the buyer's categories, by the seller's codes
	catsHacia := map[int]Categoria{}
	for _, a := range comps {
		cat, _ := s.Categoria(ctx, t.Desde, a.CategoriaID)
		var id int
		if err := s.pool.QueryRow(ctx, `SELECT id FROM activo_categorias WHERE empresa_id=$1 AND codigo=$2`, t.Hacia, cat.Codigo).Scan(&id); err != nil {
			return t, contab.ValidationError{fmt.Sprintf("cree en la empresa adquirente la categoría %s", cat.Codigo)}
		}
		if catsHacia[a.CategoriaID], err = s.Categoria(ctx, t.Hacia, id); err != nil {
			return t, err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return t, err
	}
	defer tx.Rollback(ctx)
	if err := bloquear(ctx, tx, []int{t.Desde, t.Hacia}); err != nil {
		return t, err
	}
	hAntes, hRol := money.Rate(0), ""
	if hacia != nil {
		hAntes, hRol = hacia.Porcentaje, hacia.Rol
	}
	if err := tx.QueryRow(ctx, `INSERT INTO unidad_transferencias (unidad_id, desde_empresa, hacia_empresa, porcentaje, desde_antes, hacia_antes,
			hacia_rol_antes, fecha, precio, usuario_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, t.UnidadID, t.Desde, t.Hacia,
		t.Porcentaje, desde.Porcentaje, hAntes, hRol, t.Fecha, t.Precio, nullUsuario(usuario)).Scan(&t.ID); err != nil {
		return t, err
	}
	// the seller retires its fraction of each component
	fraccion := proporcion(t.Porcentaje, desde.Porcentaje)
	glosa := recortar(strings.ToUpper(fmt.Sprintf("TRANSFERENCIA %s%% UNIDAD %s %s", t.Porcentaje.Display(), u.Numero, u.Inmueble)), 60)
	var op operacion
	var base money.Precise
	type salida struct {
		a     Activo
		costo money.Precise
	}
	var salidas []salida
	for _, a := range comps {
		if a.CostoVigente() <= 0 {
			continue
		}
		if err := fechaDeRetiro(ctx, tx, t.Desde, a, t.Fecha, "la transferencia"); err != nil {
			return t, err
		}
		cuenta := cfg.contraBaja(a, Venta)
		if cfg.Subdiario == "" || cuenta == "" {
			return t, contab.ValidationError{"configure el subdiario y la cuenta de costo neto de enajenación de la empresa que transfiere"}
		}
		var costo money.Precise
		if fraccion >= cien {
			op.baja(a, Baja{Fecha: t.Fecha, Tipo: Venta, Glosa: glosa}, cuenta)
			costo = a.CostoVigente()
		} else {
			r := op.parcial(a, Retiro{Fecha: t.Fecha, Tipo: Venta, Porcentaje: fraccion, Glosa: glosa}, cuenta)
			costo = r.Parte.Costo
		}
		salidas = append(salidas, salida{a, costo})
		base += costo
	}
	vid, err := s.asentar(ctx, tx, t.Desde, usuario, cfg.Subdiario, t.Fecha, glosa, op, 0, 0)
	if err != nil {
		return t, err
	}
	fallo := func(err error) (TransferenciaCuota, error) {
		s.anularComprobante(context.WithoutCancel(ctx), t.Desde, vid)
		return t, err
	}
	for _, q := range []string{`UPDATE activos_retiros SET transferencia_id=$1 WHERE comprobante_id=$2`,
		`UPDATE activos_bajas SET transferencia_id=$1 WHERE comprobante_id=$2`,
		`UPDATE unidad_transferencias SET comprobante_id=$2 WHERE id=$1`} {
		if vid == 0 {
			break
		}
		if _, err := tx.Exec(ctx, q, t.ID, vid); err != nil {
			return fallo(err)
		}
	}
	// the buyer registers its new assets at the price
	var asignado money.Amount
	for i, x := range salidas {
		cat := catsHacia[x.a.CategoriaID]
		n := s.Nuevo(ctx, t.Hacia, cat.ID)
		n.Codigo, n.Descripcion, n.UnidadID, n.Componente = x.a.Codigo, x.a.Descripcion, t.UnidadID, x.a.Componente
		n.Marca, n.Modelo, n.Serie, n.Ubicacion = x.a.Marca, x.a.Modelo, x.a.Serie, x.a.Ubicacion
		n.FechaAdquisicion, n.FechaInicioUso = t.Fecha, t.Fecha
		precio := t.Precio - asignado
		if i < len(salidas)-1 && base > 0 {
			precio = money.PreciseFrom(t.Precio).MulDiv(int64(x.costo), int64(base)).Cents()
		}
		asignado += precio
		if precio <= 0 {
			continue
		}
		n.Costo = money.PreciseFrom(precio)
		if x.a.Componente == Terreno {
			n.VidaUtilMeses, n.TasaTributaria = 0, 0
		}
		// a component the buyer already holds keeps its code: the new part
		// takes the next free one
		n.Codigo = s.codigoLibreEn(ctx, t.Hacia, n.Codigo)
		id, err := s.Guardar(ctx, t.Hacia, n)
		if err != nil {
			return fallo(prefijo("empresa adquirente: ", err))
		}
		if _, err := tx.Exec(ctx, `UPDATE activos SET transferencia_id=$2 WHERE id=$1`, id, t.ID); err != nil {
			s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM activos WHERE id=$1`, id)
			return fallo(err)
		}
	}
	// the shares
	if _, err := tx.Exec(ctx, `UPDATE unidad_cuotas SET porcentaje = porcentaje - $3 WHERE unidad_id=$1 AND empresa_id=$2`,
		t.UnidadID, t.Desde, t.Porcentaje); err != nil {
		return fallo(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_cuotas WHERE unidad_id=$1 AND empresa_id=$2 AND porcentaje = 0
		AND NOT EXISTS (SELECT 1 FROM activos a WHERE a.unidad_id=$1 AND a.empresa_id=$2
			AND NOT EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id))`, t.UnidadID, t.Desde); err != nil {
		return fallo(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO unidad_cuotas (unidad_id, empresa_id, porcentaje, rol, clasificacion) VALUES ($1,$2,$3,'propietaria',$4)
		ON CONFLICT (unidad_id, empresa_id) DO UPDATE SET porcentaje = unidad_cuotas.porcentaje + EXCLUDED.porcentaje, rol = 'propietaria'`,
		t.UnidadID, t.Hacia, t.Porcentaje, desde.Clasificacion); err != nil {
		return fallo(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fallo(err)
	}
	t.ComprobanteID = vid
	return t, nil
}

// codigoLibreEn is codigo, or codigo followed by a number, unused in a
// company.
func (s *Service) codigoLibreEn(ctx context.Context, empresa int, codigo string) string {
	for n := 0; ; n++ {
		c := codigo
		if n > 0 {
			c = fmt.Sprintf("%s-%d", codigo, n+1)
		}
		var usado bool
		s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM activos WHERE empresa_id=$1 AND codigo=$2)`, empresa, c).Scan(&usado)
		if !usado {
			return c
		}
	}
}

func (s *Service) Transferencias(ctx context.Context, unidad int64) ([]TransferenciaCuota, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.unidad_id, t.desde_empresa, t.hacia_empresa, d.codigo || ' · ' || d.nombre,
			h.codigo || ' · ' || h.nombre, t.porcentaje, t.fecha, t.precio, COALESCE(t.comprobante_id, 0), COALESCE(k.subdiario || '-' || k.numero, '')
		FROM unidad_transferencias t JOIN empresas d ON d.id = t.desde_empresa JOIN empresas h ON h.id = t.hacia_empresa
		LEFT JOIN comprobantes k ON k.id = t.comprobante_id WHERE t.unidad_id=$1 ORDER BY t.fecha, t.id`, unidad)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TransferenciaCuota])
}

// AnularTransferencia undoes a unit's last quota transfer: the seller's
// retirements and voucher, the buyer's assets and the shares, while
// neither company has computed a month from its own and nothing happened
// to the unit since.
func (s *Service) AnularTransferencia(ctx context.Context, id int64) error {
	var t TransferenciaCuota
	var dAntes, hAntes money.Rate
	var hRol string
	err := s.pool.QueryRow(ctx, `SELECT unidad_id, desde_empresa, hacia_empresa, fecha, COALESCE(comprobante_id, 0), desde_antes, hacia_antes,
			hacia_rol_antes FROM unidad_transferencias WHERE id=$1`, id).Scan(&t.UnidadID, &t.Desde, &t.Hacia, &t.Fecha, &t.ComprobanteID,
		&dAntes, &hAntes, &hRol)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"la transferencia no existe"}
	}
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := bloquear(ctx, tx, []int{t.Desde, t.Hacia}); err != nil {
		return err
	}
	for _, e := range []int{t.Desde, t.Hacia} {
		if err := sinCalculoDesde(ctx, tx, e, t.Fecha, "anular la transferencia"); err != nil {
			return err
		}
	}
	var despues bool
	tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unidad_transferencias WHERE unidad_id=$1 AND (fecha, id) > ($2, $3))
		OR EXISTS (SELECT 1 FROM unidad_ventas WHERE unidad_id=$1 AND fecha >= $2)
		OR EXISTS (SELECT 1 FROM unidad_areas WHERE unidad_id=$1 AND fecha > $2)
		OR EXISTS (SELECT 1 FROM activos a WHERE a.transferencia_id = $3 AND (EXISTS (SELECT 1 FROM activos_retiros r WHERE r.activo_id = a.id)
			OR EXISTS (SELECT 1 FROM activos_bajas b WHERE b.activo_id = a.id)))`, t.UnidadID, t.Fecha, id).Scan(&despues)
	if despues {
		return contab.ValidationError{"la unidad tiene movimientos posteriores a la transferencia; anúlelos primero"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM unidad_transferencias WHERE id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO unidad_cuotas (unidad_id, empresa_id, porcentaje, rol, clasificacion)
		SELECT $1, $2, $3, 'propietaria', COALESCE((SELECT clasificacion FROM unidad_cuotas WHERE unidad_id=$1 AND empresa_id=$4), 'inversion')
		ON CONFLICT (unidad_id, empresa_id) DO UPDATE SET porcentaje = EXCLUDED.porcentaje, rol = 'propietaria'`,
		t.UnidadID, t.Desde, dAntes, t.Hacia); err != nil {
		return err
	}
	if hRol == "" {
		_, err = tx.Exec(ctx, `DELETE FROM unidad_cuotas WHERE unidad_id=$1 AND empresa_id=$2`, t.UnidadID, t.Hacia)
	} else {
		_, err = tx.Exec(ctx, `UPDATE unidad_cuotas SET porcentaje=$3, rol=$4 WHERE unidad_id=$1 AND empresa_id=$2`, t.UnidadID, t.Hacia, hAntes, hRol)
	}
	if err != nil {
		return err
	}
	if err := s.anularComprobante(ctx, t.Desde, t.ComprobanteID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EmpresasDelInmueble are the companies that hold a share (owner or
// manager) in any unit of a property, or in its defaults.
func (s *Service) EmpresasDelInmueble(ctx context.Context, inmueble int) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT empresa_id FROM (
			SELECT q.empresa_id FROM unidad_cuotas q JOIN unidades u ON u.id = q.unidad_id WHERE u.inmueble_id = $1
			UNION SELECT empresa_id FROM inmueble_cuotas WHERE inmueble_id = $1) x ORDER BY 1`, inmueble)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}
