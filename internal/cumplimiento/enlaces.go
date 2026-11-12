package cumplimiento

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"strings"

	"github.com/jackc/pgx/v5"

	"contabb/internal/compras"
	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- enlace del contratista ----

type contratistaKey struct{}

// ComoContratista marks the work recorded with ctx as the contractor's,
// done through the order's link.
func ComoContratista(ctx context.Context) context.Context {
	return context.WithValue(ctx, contratistaKey{}, true)
}

func esContratista(ctx context.Context) bool { v, _ := ctx.Value(contratistaKey{}).(bool); return v }

// CompartirOrden returns the token of an order's link for its contractor,
// creating it the first time. The link works while the order is being
// worked on.
func (s *Service) CompartirOrden(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	var token string
	err := s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		if o.Enlace != "" {
			token = o.Enlace
			return nil
		}
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		token = base64.RawURLEncoding.EncodeToString(b)
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET enlace=$2 WHERE id=$1`, id, token); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "enlace del contratista creado", "")
	})
	return token, err
}

// RevocarEnlace disables the contractor's link of an open order.
func (s *Service) RevocarEnlace(ctx context.Context, empresa, usuario int, id int64) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso, EnRevision}, func(tx pgx.Tx, o Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET enlace=NULL WHERE id=$1`, id); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "enlace del contratista desactivado", "")
	})
}

// OrdenPorEnlace finds the order of a contractor's link, with its company.
// The context must carry the link's licence.
func (s *Service) OrdenPorEnlace(ctx context.Context, token string) (Orden, int, error) {
	if len(token) < 20 {
		return Orden{}, 0, pgx.ErrNoRows
	}
	var empresa int
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT o.empresa_id, o.id FROM cumplimiento_ordenes o JOIN licencias l ON l.id = o.licencia_id
		WHERE o.enlace=$1 AND l.activo`, token).Scan(&empresa, &id)
	if err != nil {
		return Orden{}, 0, err
	}
	o, err := s.Orden(ctx, empresa, id)
	return o, empresa, err
}

// NotaContratista records a note of the contractor in the order's history.
func (s *Service) NotaContratista(ctx context.Context, empresa int, id int64, nota string) error {
	nota = strings.TrimSpace(nota)
	if nota == "" {
		return contab.ValidationError{"escriba la nota"}
	}
	if r := []rune(nota); len(r) > 1000 {
		nota = string(r[:1000])
	}
	return s.conOrden(ComoContratista(ctx), empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		if err := iniciarSiFalta(ComoContratista(ctx), tx, empresa, 0, o); err != nil {
			return err
		}
		return historial(ComoContratista(ctx), tx, empresa, id, 0, "nota", nota)
	})
}

// ---- orden de compra y conformidad ----

// GenerarOrdenCompra makes the purchase order of a contractor's order: the
// service at the obligation's reference cost, delivered by the due date,
// charged to its area. The order is linked to it.
func (s *Service) GenerarOrdenCompra(ctx context.Context, empresa, usuario int, id int64) (int64, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	if !o.Abierta() {
		return 0, contab.ValidationError{"la orden está cerrada"}
	}
	if o.OrdenCompraID != 0 {
		if oc, err := s.cmp.Orden(ctx, empresa, o.OrdenCompraID); err == nil && oc.Estado != compras.Anulada {
			return 0, contab.ValidationError{fmt.Sprintf("la orden ya tiene la orden de compra %s", oc.Codigo())}
		}
	}
	b, err := s.Obligacion(ctx, empresa, o.ObligacionID)
	if err != nil {
		return 0, err
	}
	if b.Ejecucion != "tercero" || b.ProveedorDoc == "" {
		return 0, contab.ValidationError{"indique en la obligación el RUC del contratista"}
	}
	if b.Costo <= 0 {
		return 0, contab.ValidationError{"indique en la obligación el costo referencial del servicio"}
	}
	tipoDoc := "6"
	if len(b.ProveedorDoc) == 8 {
		tipoDoc = "1"
	}
	valor := new(big.Rat).SetFrac64(int64(b.Costo), 100).FloatString(2)
	observ := fmt.Sprintf("CUMPLIMIENTO %s · %s", o.Folio(), b.Nombre)
	if b.Contrato != "" {
		observ += " · CONTRATO " + b.Contrato
	}
	entrega := o.Vence
	if entrega.Before(hoy()) {
		entrega = hoy() // an overdue order is wanted now
	}
	oc := compras.Orden{Fecha: hoy(), ProveedorTipoDoc: tipoDoc, ProveedorDoc: b.ProveedorDoc, ProveedorNombre: b.Proveedor, Moneda: "PEN",
		FechaEntrega: entrega, LugarEntrega: b.Elemento, Observaciones: observ,
		Lineas: []compras.Linea{{Descripcion: o.Titulo, Unidad: "ZZ", Cantidad: "1", ValorUnitario: valor, TipoIGV: 1, CentroCosto: b.Area}}}
	ocID, err := s.cmp.Guardar(ctx, empresa, usuario, oc)
	if err != nil {
		return 0, err
	}
	err = s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso, EnRevision}, func(tx pgx.Tx, _ Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET orden_compra_id=$2 WHERE id=$1`, id, ocID); err != nil {
			return err
		}
		nueva, _ := s.cmp.Orden(ctx, empresa, ocID)
		return historial(ctx, tx, empresa, id, usuario, "orden de compra generada", nueva.Codigo())
	})
	return ocID, err
}

// OrdenCompra returns the purchase order linked to an order, if any.
func (s *Service) OrdenCompra(ctx context.Context, empresa int, o Orden) (compras.Orden, bool) {
	if o.OrdenCompraID == 0 {
		return compras.Orden{}, false
	}
	oc, err := s.cmp.Orden(ctx, empresa, o.OrdenCompraID)
	return oc, err == nil
}

// PendienteDeConformidad tells whether a closed order's purchase order
// still has its service to be found conforming.
func PendienteDeConformidad(o Orden, oc compras.Orden) bool {
	if o.Estado != Finalizada || (oc.Estado != compras.Emitida && oc.Estado != compras.Registrada) {
		return false
	}
	for _, l := range oc.Lineas {
		if !l.Completa {
			return true
		}
	}
	return false
}

// RegistrarConformidad records, on the purchase order of a finished
// order, the conformity of the service: a reception of whatever is
// pending, citing the order and its seal. It returns the message to show,
// empty when there is nothing to record.
func (s *Service) RegistrarConformidad(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	oc, ok := s.OrdenCompra(ctx, empresa, o)
	if !ok || !PendienteDeConformidad(o, oc) {
		return "", nil
	}
	r := compras.Recepcion{Fecha: hoy(), Observaciones: fmt.Sprintf("Conformidad del servicio según %s (sello %s)", o.Folio(), o.Sello[:16])}
	for i, l := range oc.Lineas {
		pedido, ok1 := new(big.Rat).SetString(l.Cantidad)
		recibido, ok2 := new(big.Rat).SetString(l.Recibido)
		if !ok1 || !ok2 {
			continue
		}
		if falta := new(big.Rat).Sub(pedido, recibido); falta.Sign() > 0 {
			r.Lineas = append(r.Lineas, compras.RecepcionLinea{Linea: i + 1, Cantidad: strings.TrimRight(strings.TrimRight(falta.FloatString(10), "0"), ".")})
		}
	}
	if _, err := s.cmp.Recibir(ctx, empresa, usuario, oc.ID, r); err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if err := historial(ctx, tx, empresa, id, usuario, "conformidad registrada", "en "+oc.Codigo()); err != nil {
		return "", err
	}
	return fmt.Sprintf("Conformidad del servicio registrada en %s.", oc.Codigo()), tx.Commit(ctx)
}

// ---- trabajadores ----

// Asistente is a worker an order covers.
type Asistente struct {
	TrabajadorID int64
	Doc, Nombre  string
	Area         string
	Asistio      bool
	Nota         string
}

func (s *Service) Asistentes(ctx context.Context, empresa int, id int64) ([]Asistente, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.numero_doc, trim(t.ap_paterno || ' ' || t.ap_materno || ', ' || t.nombres), t.centro_costo,
			a.asistio, a.nota
		FROM cumplimiento_asistentes a JOIN trabajadores t ON t.id = a.trabajador_id JOIN cumplimiento_ordenes o ON o.id = a.orden_id
		WHERE a.orden_id=$1 AND o.empresa_id=$2 ORDER BY 3`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Asistente])
}

// TrabajadorOpcion is a worker to add to an order.
type TrabajadorOpcion struct {
	ID     int64
	Nombre string
}

// TrabajadoresActivos lists the company's workers still employed.
func (s *Service) TrabajadoresActivos(ctx context.Context, empresa int) ([]TrabajadorOpcion, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, trim(ap_paterno || ' ' || ap_materno || ', ' || nombres) || ' · ' || numero_doc FROM trabajadores
		WHERE empresa_id=$1 AND (fecha_cese IS NULL OR fecha_cese >= CURRENT_DATE) ORDER BY 2`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TrabajadorOpcion])
}

// MarcarAsistencia records whether workers took part; a worker not listed
// yet is added.
func (s *Service) MarcarAsistencia(ctx context.Context, empresa, usuario int, id int64, asistio map[int64]bool, notas map[int64]string) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		presentes := 0
		for t, a := range asistio {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM trabajadores WHERE id=$1 AND empresa_id=$2)`, t, empresa).Scan(&ok); err != nil || !ok {
				return contab.ValidationError{"el trabajador no existe"}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_asistentes (orden_id, trabajador_id, asistio, nota) VALUES ($1,$2,$3,$4)
				ON CONFLICT (orden_id, trabajador_id) DO UPDATE SET asistio=EXCLUDED.asistio, nota=EXCLUDED.nota`,
				id, t, a, strings.TrimSpace(notas[t])); err != nil {
				return err
			}
			if a {
				presentes++
			}
		}
		if err := iniciarSiFalta(ctx, tx, empresa, usuario, o); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "asistencia registrada", fmt.Sprintf("%d presentes de %d", presentes, len(asistio)))
	})
}

// QuitarAsistente removes a worker from an order being worked on.
func (s *Service) QuitarAsistente(ctx context.Context, empresa, usuario int, id, trabajador int64) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		t, err := tx.Exec(ctx, `DELETE FROM cumplimiento_asistentes WHERE orden_id=$1 AND trabajador_id=$2`, id, trabajador)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 0 {
			return contab.ValidationError{"el trabajador no está en la orden"}
		}
		return historial(ctx, tx, empresa, id, usuario, "trabajador quitado", "")
	})
}

// ---- vínculos con los demás módulos ----

// Vinculo selects the orders of an asset, a property unit, a contractor or
// a worker (one of them).
type Vinculo struct {
	ActivoID, UnidadID, TrabajadorID int64
	ProveedorDoc                     string
}

// OrdenesDeVinculo lists the latest 50 orders of what v names.
func (s *Service) OrdenesDeVinculo(ctx context.Context, empresa int, v Vinculo) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1
			AND ($2 = 0 OR b.activo_id = $2) AND ($3 = 0 OR b.unidad_id = $3) AND ($4 = '' OR o.proveedor_doc = $4)
			AND ($5 = 0 OR EXISTS (SELECT 1 FROM cumplimiento_asistentes s WHERE s.orden_id = o.id AND s.trabajador_id = $5))
			AND ($2 <> 0 OR $3 <> 0 OR $4 <> '' OR $5 <> 0)
		ORDER BY o.vence DESC, o.numero DESC LIMIT 50`, empresa, v.ActivoID, v.UnidadID, v.ProveedorDoc, v.TrabajadorID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

// Plazo sums up how a contractor met its agreed response time.
type Plazo struct {
	Ordenes, ATiempo int     // finished orders with an agreed time, and those finished within it
	Dias             float64 // average days from opening to closing
	Monto            money.Amount
}

// Pct is the share on time, or -1 with nothing to measure.
func (p Plazo) Pct() int {
	if p.Ordenes == 0 {
		return -1
	}
	return p.ATiempo * 100 / p.Ordenes
}

// PlazoContratista measures a contractor's finished orders against the
// response time of their obligations.
func (s *Service) PlazoContratista(ctx context.Context, empresa int, doc string) (Plazo, error) {
	var p Plazo
	var dias *float64
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE o.cerrada::date - o.creado::date <= b.sla_dias),
			avg(o.cerrada::date - o.creado::date)::float8, COALESCE(sum(o.monto), 0)
		FROM cumplimiento_ordenes o JOIN cumplimiento_obligaciones b ON b.id = o.obligacion_id
		WHERE o.empresa_id=$1 AND o.proveedor_doc=$2 AND o.estado='finalizada' AND b.sla_dias > 0`, empresa, doc).
		Scan(&p.Ordenes, &p.ATiempo, &dias, &p.Monto)
	if dias != nil {
		p.Dias = *dias
	}
	return p, err
}

// ActivoOpcion is a fixed asset or property unit to link.
type ActivoOpcion struct {
	ID     int64
	Nombre string
}

func (s *Service) ActivosOpciones(ctx context.Context, empresa int) ([]ActivoOpcion, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, codigo || ' · ' || descripcion FROM activos WHERE empresa_id=$1 ORDER BY codigo LIMIT 2000`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActivoOpcion])
}

func (s *Service) UnidadesOpciones(ctx context.Context) ([]ActivoOpcion, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, i.codigo || ' ' || u.numero || ' · ' || u.descripcion FROM unidades u
		JOIN inmuebles i ON i.id = u.inmueble_id ORDER BY i.codigo, u.numero LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActivoOpcion])
}
