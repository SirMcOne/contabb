package alquileres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// Cuota is a concept's monthly instalment.
type Cuota struct {
	ID          int64
	ConceptoID  int64
	Concepto    string
	EmpresaID   int
	Empresa     string
	Periodo     time.Time // first day of the month
	Vencimiento time.Time
	Importe     money.Amount // before IGV
	AfectoIGV   bool
	Estado      string
	CpeID       int64
}

// States of an instalment.
const (
	Pendiente = "pendiente"
	Facturada = "facturada"
	Anulada   = "anulada"
)

func inicioMes(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC) }
func finMes(t time.Time) time.Time    { return inicioMes(t).AddDate(0, 1, -1) }

// Prorrateo is a monthly amount for the part of the month (periodo) that
// falls between desde and hasta: whole months pay whole; the first and the
// last pay their days over the month's days.
func Prorrateo(mensual money.Amount, periodo, desde, hasta time.Time) money.Amount {
	ini, fin := inicioMes(periodo), finMes(periodo)
	if desde.After(ini) {
		ini = desde
	}
	if hasta.Before(fin) {
		fin = hasta
	}
	if fin.Before(ini) {
		return 0
	}
	dias := int(fin.Sub(ini).Hours()/24) + 1
	total := finMes(periodo).Day()
	if dias >= total {
		return mensual
	}
	return money.PreciseFrom(mensual).MulDiv(int64(dias), int64(total)).Cents()
}

// Cronograma lists a contract's instalments by month and concept.
func (s *Service) Cronograma(ctx context.Context, contrato int64) ([]Cuota, error) {
	rows, err := s.pool.Query(ctx, `SELECT q.id, q.concepto_id, k.descripcion, k.empresa_id, e.codigo || ' · ' || e.nombre, q.periodo, q.vencimiento,
			q.importe, k.afecto_igv, q.estado, COALESCE(q.cpe_id, 0)
		FROM contrato_cuotas q JOIN contrato_conceptos k ON k.id = q.concepto_id JOIN empresas e ON e.id = k.empresa_id
		WHERE q.contrato_id=$1 ORDER BY q.periodo, k.id`, contrato)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Cuota])
}

// cuotasDe builds the instalments of a contract from its start to its
// term: one per concept and month, due on the payment day (not before the
// contract starts).
func cuotasDe(c Contrato) []Cuota {
	var out []Cuota
	for p := inicioMes(c.Inicio); !p.After(c.Termino()); p = p.AddDate(0, 1, 0) {
		for _, k := range c.Conceptos {
			imp := Prorrateo(k.Importe, p, c.Inicio, c.Termino())
			if imp <= 0 {
				continue
			}
			vence := time.Date(p.Year(), p.Month(), c.DiaPago, 0, 0, 0, 0, time.UTC)
			if vence.Before(c.Inicio) {
				vence = c.Inicio
			}
			out = append(out, Cuota{ConceptoID: k.ID, Concepto: k.Descripcion, EmpresaID: k.EmpresaID, Periodo: p, Vencimiento: vence,
				Importe: imp, AfectoIGV: k.AfectoIGV, Estado: Pendiente})
		}
	}
	return out
}

// Activar puts a draft in force: no unit may be in another contract in
// force over the same dates, and its schedule is generated.
func (s *Service) Activar(ctx context.Context, id int64) error {
	c, err := s.Contrato(ctx, id)
	if err != nil {
		return err
	}
	if c.Estado != Borrador {
		return contab.ValidationError{"el contrato ya no es un borrador"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7103, 0)`); err != nil {
		return err
	}
	var choque string
	tx.QueryRow(ctx, `SELECT COALESCE(min(o.codigo || ' (unidad ' || u.numero || ')'), '') FROM contratos o
		JOIN contrato_unidades x ON x.contrato_id = o.id JOIN unidades u ON u.id = x.unidad_id
		WHERE o.id <> $1 AND o.estado = 'vigente' AND x.unidad_id IN (SELECT unidad_id FROM contrato_unidades WHERE contrato_id = $1)
			AND o.inicio <= $3 AND COALESCE(o.fecha_termino, o.fin) >= $2`, id, c.Inicio, c.Fin).Scan(&choque)
	if choque != "" {
		return contab.ValidationError{"la unidad ya está alquilada en esas fechas por el contrato " + choque}
	}
	for _, q := range cuotasDe(c) {
		if _, err := tx.Exec(ctx, `INSERT INTO contrato_cuotas (contrato_id, concepto_id, periodo, vencimiento, importe) VALUES ($1,$2,$3,$4,$5)`,
			id, q.ConceptoID, q.Periodo, q.Vencimiento, q.Importe); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE contratos SET estado='vigente' WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Terminar ends a contract in force at fecha: at its term (finalizado) or
// early (resuelto). Pending instalments of later months are annulled and
// the instalment of fecha's month, if pending, pays only its days.
func (s *Service) Terminar(ctx context.Context, id int64, fecha time.Time, resuelto bool) error {
	c, err := s.Contrato(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case c.Estado != Vigente:
		return contab.ValidationError{"solo se termina un contrato vigente"}
	case fecha.IsZero() || fecha.Before(c.Inicio):
		return contab.ValidationError{"la fecha de término debe ser posterior al inicio"}
	case fecha.After(c.Fin):
		return contab.ValidationError{"la fecha de término no puede pasar del fin del contrato; amplíe el plazo con un contrato nuevo"}
	}
	var facturadaDespues bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contrato_cuotas WHERE contrato_id=$1 AND periodo > $2 AND estado='facturada')`,
		id, inicioMes(fecha)).Scan(&facturadaDespues)
	if facturadaDespues {
		return contab.ValidationError{"hay cuotas posteriores ya facturadas; anule esos comprobantes primero"}
	}
	estado := Finalizado
	if resuelto {
		estado = Resuelto
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE contrato_cuotas SET estado='anulada' WHERE contrato_id=$1 AND periodo > $2 AND estado='pendiente'`,
		id, inicioMes(fecha)); err != nil {
		return err
	}
	for _, k := range c.Conceptos {
		imp := Prorrateo(k.Importe, fecha, c.Inicio, fecha)
		if _, err := tx.Exec(ctx, `UPDATE contrato_cuotas SET importe=$3 WHERE concepto_id=$1 AND periodo=$2 AND estado='pendiente'`,
			k.ID, inicioMes(fecha), imp); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE contratos SET estado=$2, fecha_termino=$3 WHERE id=$1`, id, estado, fecha); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Reabrir takes an ended contract back in force while it has not passed
// its end: annulled instalments come back with their full amounts.
func (s *Service) Reabrir(ctx context.Context, id int64) error {
	c, err := s.Contrato(ctx, id)
	if err != nil {
		return err
	}
	if c.Estado != Finalizado && c.Estado != Resuelto {
		return contab.ValidationError{"el contrato no está terminado"}
	}
	c.FechaTermino = time.Time{}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, q := range cuotasDe(c) {
		if _, err := tx.Exec(ctx, `UPDATE contrato_cuotas SET importe=$3, estado='pendiente' WHERE concepto_id=$1 AND periodo=$2 AND estado <> 'facturada'`,
			q.ConceptoID, q.Periodo, q.Importe); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE contratos SET estado='vigente', fecha_termino=NULL WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// VolverABorrador takes a contract in force without invoiced instalments
// back to draft, deleting its schedule.
func (s *Service) VolverABorrador(ctx context.Context, id int64) error {
	var facturadas, garantias bool
	s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contrato_cuotas WHERE contrato_id=$1 AND estado='facturada'),
		EXISTS (SELECT 1 FROM garantia_movimientos m JOIN contrato_garantias g ON g.id = m.garantia_id WHERE g.contrato_id=$1)`, id).Scan(&facturadas, &garantias)
	if facturadas || garantias {
		return contab.ValidationError{"el contrato tiene cuotas facturadas o movimientos de garantías"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM contrato_cuotas WHERE contrato_id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE contratos SET estado='borrador', fecha_termino=NULL WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Estados comerciales of a unit.
const (
	Arrendada = "arrendada"
	Vacia     = "vacia"
	UsoPropio = "uso_propio"
)

// EstadosComerciales tells, for each unit of a property at fecha, whether
// it is rented (a contract in force covers it), used by the company that
// reads it (its share is classified own use) or vacant.
func (s *Service) EstadosComerciales(ctx context.Context, empresa, inmueble int, fecha time.Time) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id,
			CASE WHEN EXISTS (SELECT 1 FROM contrato_unidades x JOIN contratos c ON c.id = x.contrato_id
					WHERE x.unidad_id = u.id AND c.estado IN ('vigente', 'finalizado', 'resuelto') AND c.inicio <= $3
						AND COALESCE(c.fecha_termino, c.fin) >= $3) THEN 'arrendada'
				WHEN EXISTS (SELECT 1 FROM unidad_cuotas q WHERE q.unidad_id = u.id AND q.empresa_id = $1 AND q.clasificacion = 'uso_propio')
					THEN 'uso_propio'
				ELSE 'vacia' END
		FROM unidades u WHERE u.inmueble_id = $2`, empresa, inmueble, fecha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var e string
		if err := rows.Scan(&id, &e); err != nil {
			return nil, err
		}
		out[id] = e
	}
	return out, rows.Err()
}

// ContratosDeUnidad lists the contracts that cover a unit, latest first.
func (s *Service) ContratosDeUnidad(ctx context.Context, unidad int64) ([]Contrato, error) {
	return s.Contratos(ctx, Filtro{UnidadID: unidad})
}

// NombreEstado is a state in words.
func NombreEstado(e string) string {
	n := map[string]string{Borrador: "Borrador", Vigente: "Vigente", Finalizado: "Finalizado", Resuelto: "Resuelto",
		Arrendada: "Arrendada", Vacia: "Vacía", UsoPropio: "Uso propio", Pendiente: "Pendiente", Facturada: "Facturada", Anulada: "Anulada"}[e]
	if n == "" {
		return strings.ToUpper(e[:min(1, len(e))]) + e[min(1, len(e)):]
	}
	return n
}
