package cumplimiento

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// States of an order.
const (
	PorIniciar = "por_iniciar"
	EnProceso  = "en_proceso"
	EnRevision = "en_revision"
	Finalizada = "finalizada"
	NoAplica   = "no_aplica"
)

// Estados in the board's order, with their names.
var Estados = []Opcion{{PorIniciar, "Por iniciar"}, {EnProceso, "En proceso"}, {EnRevision, "En revisión"}, {Finalizada, "Finalizada"},
	{NoAplica, "No aplica"}}

func NombreEstado(c string) string { return nombre(Estados, c) }

// Orden carries out an obligation once.
type Orden struct {
	ID                         int64
	Numero                     int
	ObligacionID               int64
	Codigo, Obligacion         string // the obligation's
	Area, Categoria            string
	Titulo                     string
	Vence                      time.Time
	Prioridad                  string
	ResponsableID, AprobadorID int
	Responsable, Aprobador     string
	Estado                     string
	Origen                     string
	Observacion, Notas         string
	Monto                      money.Amount
	Documento                  string
	NuevoVence                 time.Time
	Justificacion              string
	EnviadaPorID               int
	Cerrada                    time.Time
	CerradaPor                 string
	Sello                      string
	CorrigeID                  int64
	Creado                     time.Time
	Hechos, Pasos, Evidencias  int
	Modo                       string // the obligation's
	PideEvidencia, PideAprob   bool
	OrdenCompraID              int64
	Enlace                     string // token of the contractor's link
	Asistentes, Asistieron     int
}

// Folio is the order's printed number.
func (o Orden) Folio() string { return fmt.Sprintf("CU-%06d", o.Numero) }

// Abierta tells an order not closed yet.
func (o Orden) Abierta() bool { return o.Estado != Finalizada && o.Estado != NoAplica }

// Editable tells whether its checklist, evidence and data can change.
func (o Orden) Editable() bool { return o.Estado == PorIniciar || o.Estado == EnProceso }

// Vencida tells an open order past its due date.
func (o Orden) Vencida() bool { return o.Abierta() && o.Vence.Before(hoy()) }

// Avance is the share of the checklist done, in percent.
func (o Orden) Avance() int {
	if o.Pasos == 0 {
		return 100
	}
	return o.Hechos * 100 / o.Pasos
}

const ordenSelect = `SELECT o.id, o.numero, o.obligacion_id, b.codigo, b.nombre, b.area, b.categoria, o.titulo, o.vence, o.prioridad,
		COALESCE(o.responsable_id, 0), COALESCE(o.aprobador_id, 0), COALESCE(ur.nombre, ''), COALESCE(ua.nombre, ''), o.estado, o.origen,
		o.observacion, o.notas, o.monto, o.documento, o.nuevo_vence, o.justificacion, COALESCE(o.enviada_por, 0), o.cerrada,
		COALESCE(uc.nombre, ''), o.sello, COALESCE(o.corrige_id, 0), o.creado,
		(SELECT count(*) FILTER (WHERE c.hecho IS NOT NULL) FROM cumplimiento_checklist c WHERE c.orden_id = o.id),
		(SELECT count(*) FROM cumplimiento_checklist c WHERE c.orden_id = o.id),
		(SELECT count(*) FROM cumplimiento_archivos a WHERE a.orden_id = o.id),
		b.modo, b.evidencia, b.aprobacion, COALESCE(o.orden_compra_id, 0), COALESCE(o.enlace, ''),
		(SELECT count(*) FROM cumplimiento_asistentes s WHERE s.orden_id = o.id),
		(SELECT count(*) FILTER (WHERE s.asistio) FROM cumplimiento_asistentes s WHERE s.orden_id = o.id)
	FROM cumplimiento_ordenes o JOIN cumplimiento_obligaciones b ON b.id = o.obligacion_id
	LEFT JOIN usuarios ur ON ur.id = o.responsable_id LEFT JOIN usuarios ua ON ua.id = o.aprobador_id
	LEFT JOIN usuarios uc ON uc.id = o.cerrada_por`

func scanOrden(r pgx.CollectableRow) (Orden, error) {
	var o Orden
	var nuevo, cerrada *time.Time
	err := r.Scan(&o.ID, &o.Numero, &o.ObligacionID, &o.Codigo, &o.Obligacion, &o.Area, &o.Categoria, &o.Titulo, &o.Vence, &o.Prioridad,
		&o.ResponsableID, &o.AprobadorID, &o.Responsable, &o.Aprobador, &o.Estado, &o.Origen, &o.Observacion, &o.Notas, &o.Monto,
		&o.Documento, &nuevo, &o.Justificacion, &o.EnviadaPorID, &cerrada, &o.CerradaPor, &o.Sello, &o.CorrigeID, &o.Creado,
		&o.Hechos, &o.Pasos, &o.Evidencias, &o.Modo, &o.PideEvidencia, &o.PideAprob, &o.OrdenCompraID, &o.Enlace, &o.Asistentes, &o.Asistieron)
	if nuevo != nil {
		o.NuevoVence = *nuevo
	}
	if cerrada != nil {
		o.Cerrada = *cerrada
	}
	return o, err
}

// FiltroOrdenes narrows the board.
type FiltroOrdenes struct {
	Area        string
	Responsable int
	Obligacion  int64
}

// Ordenes lists the open orders and those closed in the last 30 days,
// earliest due first.
func (s *Service) Ordenes(ctx context.Context, empresa int, f FiltroOrdenes) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1
			AND (o.estado NOT IN ('finalizada', 'no_aplica') OR o.cerrada >= now() - interval '30 days')
			AND ($2 = '' OR b.area = $2) AND ($3 = 0 OR o.responsable_id = $3) AND ($4 = 0 OR o.obligacion_id = $4)
		ORDER BY o.vence, o.numero`, empresa, f.Area, f.Responsable, f.Obligacion)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

// OrdenesDe lists every order of an obligation, newest first.
func (s *Service) OrdenesDe(ctx context.Context, empresa int, obligacion int64) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.obligacion_id=$2 ORDER BY o.vence DESC, o.numero DESC`,
		empresa, obligacion)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

// OrdenesDelMes lists the orders due in a month, for the calendar.
func (s *Service) OrdenesDelMes(ctx context.Context, empresa int, desde, hasta time.Time) ([]Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.vence BETWEEN $2 AND $3 ORDER BY o.vence, o.numero`,
		empresa, desde, hasta)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrden)
}

func (s *Service) Orden(ctx context.Context, empresa int, id int64) (Orden, error) {
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.id=$2`, empresa, id)
	if err != nil {
		return Orden{}, err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanOrden)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, contab.ValidationError{"la orden de cumplimiento no existe"}
	}
	return o, err
}

// Paso is a checklist step of an order.
type Paso struct {
	N        int
	Texto    string
	Hecho    time.Time
	HechoPor string
}

func (s *Service) Checklist(ctx context.Context, empresa int, id int64) ([]Paso, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.n, c.texto, c.hecho, COALESCE(u.nombre, '') FROM cumplimiento_checklist c
		JOIN cumplimiento_ordenes o ON o.id = c.orden_id LEFT JOIN usuarios u ON u.id = c.hecho_por
		WHERE c.orden_id=$1 AND o.empresa_id=$2 ORDER BY c.n`, id, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Paso, error) {
		var p Paso
		var hecho *time.Time
		err := r.Scan(&p.N, &p.Texto, &hecho, &p.HechoPor)
		if hecho != nil {
			p.Hecho = *hecho
			if p.HechoPor == "" {
				p.HechoPor = "contratista"
			}
		}
		return p, err
	})
}

// Evento is a line of an order's history.
type Evento struct {
	Fecha   time.Time
	Usuario string
	Accion  string
	Detalle string
}

func (s *Service) Historial(ctx context.Context, empresa int, id int64) ([]Evento, error) {
	rows, err := s.pool.Query(ctx, `SELECT h.fecha, CASE WHEN h.accion LIKE 'contratista:%' THEN 'contratista' ELSE COALESCE(u.nombre, 'contabb') END,
			h.accion, h.detalle FROM cumplimiento_historial h
		LEFT JOIN usuarios u ON u.id = h.usuario_id WHERE h.empresa_id=$1 AND h.orden_id=$2 ORDER BY h.id`, empresa, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Evento])
}

func historial(ctx context.Context, tx pgx.Tx, empresa int, orden int64, usuario int, accion, detalle string) error {
	if esContratista(ctx) {
		accion = "contratista: " + accion
	}
	_, err := tx.Exec(ctx, `INSERT INTO cumplimiento_historial (empresa_id, orden_id, usuario_id, accion, detalle) VALUES ($1,$2,$3,$4,$5)`,
		empresa, orden, nullUsuario(usuario), accion, detalle)
	return err
}

// crearOrden opens an order of an obligation due on vence, with its
// checklist; inside the caller's transaction.
func crearOrden(ctx context.Context, tx pgx.Tx, empresa, usuario int, b Obligacion, vence time.Time, origen string, corrige int64,
	detalle string) (int64, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7130, $1)`, empresa); err != nil {
		return 0, err
	}
	titulo := b.Nombre
	if b.Elemento != "" {
		titulo += " · " + b.Elemento
	}
	if b.Modo == "sunat" {
		var ruc string
		tx.QueryRow(ctx, `SELECT ruc FROM empresas WHERE id=$1`, empresa).Scan(&ruc)
		if n := len(ruc); n > 0 && ruc[n-1] >= '0' && ruc[n-1] <= '9' {
			if p := periodoSunat(ctx, tx, b.Cronograma, int(ruc[n-1]-'0'), vence); p != "" {
				titulo += " · periodo " + p
			}
		}
	}
	var corrigeID *int64
	if corrige != 0 {
		corrigeID = &corrige
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO cumplimiento_ordenes (empresa_id, numero, obligacion_id, titulo, vence, prioridad, responsable_id,
			aprobador_id, origen, corrige_id, proveedor_doc)
		SELECT $1, COALESCE(max(numero), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10 FROM cumplimiento_ordenes WHERE empresa_id=$1 RETURNING id`,
		empresa, b.ID, titulo, vence, b.Prioridad(), nullUsuario(b.ResponsableID), nullUsuario(b.AprobadorID), origen, corrigeID,
		b.ProveedorDoc).Scan(&id)
	if err != nil {
		return 0, err
	}
	for i, p := range b.Checklist {
		if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_checklist (orden_id, n, texto) VALUES ($1,$2,$3)`, id, i+1, p); err != nil {
			return 0, err
		}
	}
	if b.PorTrabajador {
		// the workers of its area (all, without an area) still employed on its due date
		if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_asistentes (orden_id, trabajador_id)
			SELECT $1, t.id FROM trabajadores t WHERE t.empresa_id=$2 AND (t.fecha_cese IS NULL OR t.fecha_cese >= $3)
				AND ($4 = '' OR t.centro_costo = $4)`, id, empresa, vence, b.Area); err != nil {
			return 0, err
		}
	}
	accion := "creada"
	if origen == "auto" {
		accion = "creada por la programación"
	}
	return id, historial(ctx, tx, empresa, id, usuario, accion, detalle)
}

// NuevaOrden opens an order by hand, due on vence.
func (s *Service) NuevaOrden(ctx context.Context, empresa, usuario int, obligacion int64, vence time.Time) (int64, error) {
	b, err := s.Obligacion(ctx, empresa, obligacion)
	if err != nil {
		return 0, err
	}
	if !b.Activa {
		return 0, contab.ValidationError{"la obligación está inactiva"}
	}
	if vence.IsZero() {
		return 0, contab.ValidationError{"indique la fecha límite"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id, err := crearOrden(ctx, tx, empresa, usuario, b, vence, "manual", 0, "")
	if err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// conOrden runs f on an order locked in a transaction, when it is in one of
// the given states.
func (s *Service) conOrden(ctx context.Context, empresa int, id int64, estados []string, f func(tx pgx.Tx, o Orden) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM cumplimiento_ordenes WHERE id=$1 AND empresa_id=$2 FOR UPDATE`, id, empresa); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.id=$2`, empresa, id)
	if err != nil {
		return err
	}
	o, err := pgx.CollectExactlyOneRow(rows, scanOrden)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"la orden de cumplimiento no existe"}
	}
	if err != nil {
		return err
	}
	ok := false
	for _, e := range estados {
		ok = ok || o.Estado == e
	}
	if !ok {
		return contab.ValidationError{fmt.Sprintf("la orden %s está %s", o.Folio(), strings.ToLower(NombreEstado(o.Estado)))}
	}
	if err := f(tx, o); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Iniciar starts an order.
func (s *Service) Iniciar(ctx context.Context, empresa, usuario int, id int64) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar}, func(tx pgx.Tx, o Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET estado='en_proceso' WHERE id=$1`, id); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "iniciada", "")
	})
}

// iniciarSiFalta starts an order still to start, when work is recorded on it.
func iniciarSiFalta(ctx context.Context, tx pgx.Tx, empresa, usuario int, o Orden) error {
	if o.Estado != PorIniciar {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET estado='en_proceso' WHERE id=$1`, o.ID); err != nil {
		return err
	}
	return historial(ctx, tx, empresa, o.ID, usuario, "iniciada", "")
}

// MarcarPaso checks (or unchecks) a checklist step.
func (s *Service) MarcarPaso(ctx context.Context, empresa, usuario int, id int64, n int, hecho bool) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		var texto string
		if err := tx.QueryRow(ctx, `UPDATE cumplimiento_checklist SET hecho = CASE WHEN $3 THEN now() END,
				hecho_por = CASE WHEN $3 THEN $4::integer END WHERE orden_id=$1 AND n=$2 RETURNING texto`,
			id, n, hecho, nullUsuario(usuario)).Scan(&texto); err != nil {
			return contab.ValidationError{"el paso no existe"}
		}
		if err := iniciarSiFalta(ctx, tx, empresa, usuario, o); err != nil {
			return err
		}
		accion := "paso hecho"
		if !hecho {
			accion = "paso desmarcado"
		}
		return historial(ctx, tx, empresa, id, usuario, accion, fmt.Sprintf("%d. %s", n, texto))
	})
}

// Datos are what the executor records on an order.
type Datos struct {
	Notas      string
	Monto      money.Amount
	Documento  string    // the supplier's invoice or the purchase order
	NuevoVence time.Time // the renewed document's expiry
}

func (s *Service) GuardarDatos(ctx context.Context, empresa, usuario int, id int64, d Datos) error {
	if d.Monto < 0 {
		return contab.ValidationError{"el monto no puede ser negativo"}
	}
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET notas=$2, monto=$3, documento=$4, nuevo_vence=$5 WHERE id=$1`,
			id, strings.TrimSpace(d.Notas), d.Monto, strings.ToUpper(strings.TrimSpace(d.Documento)), nullFecha(d.NuevoVence)); err != nil {
			return err
		}
		if err := iniciarSiFalta(ctx, tx, empresa, usuario, o); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "datos registrados", "")
	})
}

// MaxArchivo is the size limit of an uploaded file.
const MaxArchivo = 10 << 20

// tiposArchivo are the accepted file types: images, PDF, and office files
// (which are zip archives).
var tiposArchivo = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true, "application/pdf": true,
	"application/zip": true, "text/plain; charset=utf-8": true}

// Archivo is an evidence or base document, without its content.
type Archivo struct {
	ID        int64
	Nombre    string
	Tipo      string
	Tamano    int
	SHA256    string
	SubidoPor string
	Creado    time.Time
}

func nombreArchivo(n string) string {
	n = strings.TrimSpace(n)
	if i := strings.LastIndexAny(n, `/\`); i >= 0 {
		n = n[i+1:]
	}
	if r := []rune(n); len(r) > 120 {
		n = string(r[:120])
	}
	if n == "" {
		n = "archivo"
	}
	return n
}

func validarArchivo(data []byte) (string, error) {
	if len(data) == 0 {
		return "", contab.ValidationError{"elija un archivo"}
	}
	if len(data) > MaxArchivo {
		return "", contab.ValidationError{fmt.Sprintf("el archivo supera los %d MB", MaxArchivo>>20)}
	}
	tipo := http.DetectContentType(data)
	if !tiposArchivo[tipo] {
		return "", contab.ValidationError{"el archivo debe ser una imagen, un PDF, un documento de Office o texto"}
	}
	return tipo, nil
}

func huella(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// SubirEvidencia attaches a file to an order still being worked on.
func (s *Service) SubirEvidencia(ctx context.Context, empresa, usuario int, id int64, nombre string, data []byte) error {
	tipo, err := validarArchivo(data)
	if err != nil {
		return err
	}
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		n := nombreArchivo(nombre)
		if _, err := tx.Exec(ctx, `INSERT INTO cumplimiento_archivos (empresa_id, orden_id, nombre, tipo, tamano, sha256, contenido, subido_por)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, empresa, id, n, tipo, len(data), huella(data), data, nullUsuario(usuario)); err != nil {
			return err
		}
		if err := iniciarSiFalta(ctx, tx, empresa, usuario, o); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "evidencia subida", n)
	})
}

// QuitarEvidencia removes a file of an order still being worked on.
func (s *Service) QuitarEvidencia(ctx context.Context, empresa, usuario int, id, archivo int64) error {
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		var n string
		if err := tx.QueryRow(ctx, `DELETE FROM cumplimiento_archivos WHERE id=$1 AND orden_id=$2 RETURNING nombre`, archivo, id).Scan(&n); err != nil {
			return contab.ValidationError{"el archivo no existe"}
		}
		return historial(ctx, tx, empresa, id, usuario, "evidencia quitada", n)
	})
}

// Archivos lists the files of an order (or of an obligation, its base documents).
func (s *Service) Archivos(ctx context.Context, empresa int, orden, obligacion int64) ([]Archivo, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.nombre, a.tipo, a.tamano, a.sha256, COALESCE(u.nombre, ''), a.creado
		FROM cumplimiento_archivos a LEFT JOIN usuarios u ON u.id = a.subido_por
		WHERE a.empresa_id=$1 AND (a.orden_id=$2 OR a.obligacion_id=$3) ORDER BY a.id`, empresa, orden, obligacion)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Archivo])
	for i := range list {
		if list[i].SubidoPor == "" {
			list[i].SubidoPor = "contratista"
		}
	}
	return list, err
}

// Contenido returns a file of the company.
func (s *Service) Contenido(ctx context.Context, empresa int, id int64) ([]byte, string, string, error) {
	var b []byte
	var n, t string
	err := s.pool.QueryRow(ctx, `SELECT contenido, nombre, tipo FROM cumplimiento_archivos WHERE id=$1 AND empresa_id=$2`, id, empresa).
		Scan(&b, &n, &t)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", "", contab.ValidationError{"el archivo no existe"}
	}
	return b, n, t, err
}

// SubirDocumento attaches a base document (manual, policy, contract) to an obligation.
func (s *Service) SubirDocumento(ctx context.Context, empresa, usuario int, obligacion int64, nombre string, data []byte) error {
	tipo, err := validarArchivo(data)
	if err != nil {
		return err
	}
	if _, err := s.Obligacion(ctx, empresa, obligacion); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO cumplimiento_archivos (empresa_id, obligacion_id, nombre, tipo, tamano, sha256, contenido, subido_por)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, empresa, obligacion, nombreArchivo(nombre), tipo, len(data), huella(data), data,
		nullUsuario(usuario))
	return err
}

// QuitarDocumento removes a base document of an obligation.
func (s *Service) QuitarDocumento(ctx context.Context, empresa int, obligacion, id int64) error {
	t, err := s.pool.Exec(ctx, `DELETE FROM cumplimiento_archivos WHERE id=$1 AND obligacion_id=$2 AND empresa_id=$3`, id, obligacion, empresa)
	if err == nil && t.RowsAffected() == 0 {
		return contab.ValidationError{"el documento no existe"}
	}
	return err
}

// Enviar finishes the work: with every step done, the evidence and, when
// the obligation renews a document, its new expiry. It goes to review, or
// closes when the obligation needs no approval.
func (s *Service) Enviar(ctx context.Context, empresa, usuario int, id int64) (string, error) {
	var msg string
	err := s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso}, func(tx pgx.Tx, o Orden) error {
		var errs contab.ValidationError
		if o.Hechos < o.Pasos {
			errs = append(errs, fmt.Sprintf("faltan %d pasos del checklist", o.Pasos-o.Hechos))
		}
		if o.PideEvidencia && o.Evidencias == 0 {
			errs = append(errs, "suba al menos una evidencia (foto, acta o certificado)")
		}
		if o.Modo == "vencimiento" && (o.NuevoVence.IsZero() || !o.NuevoVence.After(o.Vence)) {
			errs = append(errs, "indique el nuevo vencimiento del documento renovado, posterior al actual")
		}
		if len(errs) > 0 {
			return errs
		}
		if !o.PideAprob {
			msg = "Orden finalizada."
			return s.cerrar(ctx, tx, empresa, usuario, o, Finalizada, "finalizada", "")
		}
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET estado='en_revision', enviada_por=$2, observacion='' WHERE id=$1`,
			id, nullUsuario(usuario)); err != nil {
			return err
		}
		msg = "Orden enviada a revisión."
		return historial(ctx, tx, empresa, id, usuario, "enviada a revisión", "")
	})
	return msg, err
}

// verificarClave checks a user's password, for an approval.
func (s *Service) verificarClave(ctx context.Context, usuario int, clave string) error {
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM usuarios WHERE id=$1 AND activo`, usuario).Scan(&hash); err != nil ||
		bcrypt.CompareHashAndPassword([]byte(hash), []byte(clave)) != nil {
		return contab.ValidationError{"la clave no es correcta"}
	}
	return nil
}

// Aprobar closes an order in review. Whoever approves is not who sent it,
// and confirms it with their password.
func (s *Service) Aprobar(ctx context.Context, empresa, usuario int, id int64, clave, nota string) error {
	if err := s.verificarClave(ctx, usuario, clave); err != nil {
		return err
	}
	return s.conOrden(ctx, empresa, id, []string{EnRevision}, func(tx pgx.Tx, o Orden) error {
		if o.EnviadaPorID == usuario || (o.ResponsableID == usuario && o.EnviadaPorID == 0) {
			return contab.ValidationError{"la orden la aprueba alguien distinto de quien la ejecutó"}
		}
		return s.cerrar(ctx, tx, empresa, usuario, o, Finalizada, "aprobada y finalizada", strings.TrimSpace(nota))
	})
}

// Observar sends an order in review back to work, with the reason.
func (s *Service) Observar(ctx context.Context, empresa, usuario int, id int64, nota string) error {
	nota = strings.TrimSpace(nota)
	if nota == "" {
		return contab.ValidationError{"indique qué se debe corregir"}
	}
	return s.conOrden(ctx, empresa, id, []string{EnRevision}, func(tx pgx.Tx, o Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET estado='en_proceso', observacion=$2 WHERE id=$1`, id, nota); err != nil {
			return err
		}
		return historial(ctx, tx, empresa, id, usuario, "observada", nota)
	})
}

// MarcarNoAplica closes an open order that did not apply, with the reason,
// confirmed with the user's password.
func (s *Service) MarcarNoAplica(ctx context.Context, empresa, usuario int, id int64, clave, justificacion string) error {
	justificacion = strings.TrimSpace(justificacion)
	if justificacion == "" {
		return contab.ValidationError{"indique por qué no aplica"}
	}
	if err := s.verificarClave(ctx, usuario, clave); err != nil {
		return err
	}
	return s.conOrden(ctx, empresa, id, []string{PorIniciar, EnProceso, EnRevision}, func(tx pgx.Tx, o Orden) error {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET justificacion=$2 WHERE id=$1`, id, justificacion); err != nil {
			return err
		}
		return s.cerrar(ctx, tx, empresa, usuario, o, NoAplica, "no aplica", justificacion)
	})
}

// sello is the SHA-256 of the closed order's content: its data, checklist
// and the fingerprints of its evidence.
func sello(ctx context.Context, tx pgx.Tx, o Orden, estado string, cierre time.Time, usuario int) (string, error) {
	var contenido []byte
	err := tx.QueryRow(ctx, `SELECT jsonb_build_object(
			'orden', $1::bigint, 'numero', $2::integer, 'obligacion', $3::bigint, 'vence', $4::date, 'estado', $5::text,
			'cierre', $6::timestamptz, 'cerrada_por', $7::integer,
			'datos', (SELECT jsonb_build_object('notas', notas, 'monto', monto, 'documento', documento, 'nuevo_vence', nuevo_vence,
				'justificacion', justificacion) FROM cumplimiento_ordenes WHERE id=$1),
			'checklist', COALESCE((SELECT jsonb_agg(jsonb_build_array(n, texto, hecho, hecho_por) ORDER BY n) FROM cumplimiento_checklist
				WHERE orden_id=$1), '[]'),
			'evidencias', COALESCE((SELECT jsonb_agg(jsonb_build_array(nombre, sha256) ORDER BY id) FROM cumplimiento_archivos
				WHERE orden_id=$1), '[]'))::text`,
		o.ID, o.Numero, o.ObligacionID, o.Vence, estado, cierre, usuario).Scan(&contenido)
	if err != nil {
		return "", err
	}
	return huella(contenido), nil
}

// cerrar closes an order and moves its obligation's next due date: from
// the closing day (desde la última ejecución) or to the renewed document's
// expiry (al vencer un documento).
func (s *Service) cerrar(ctx context.Context, tx pgx.Tx, empresa, usuario int, o Orden, estado, accion, detalle string) error {
	var cierre time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&cierre); err != nil {
		return err
	}
	h, err := sello(ctx, tx, o, estado, cierre, usuario)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cumplimiento_ordenes SET estado=$2, cerrada=$3, cerrada_por=$4, sello=$5 WHERE id=$1`,
		o.ID, estado, cierre, nullUsuario(usuario), h); err != nil {
		return err
	}
	var frecuencia, modo string
	var cadaDias int
	if err := tx.QueryRow(ctx, `SELECT frecuencia, modo, cada_dias FROM cumplimiento_obligaciones WHERE id=$1`, o.ObligacionID).
		Scan(&frecuencia, &modo, &cadaDias); err != nil {
		return err
	}
	var proxima time.Time
	switch {
	case modo == "ultima" && frecuencia != "unica":
		proxima = siguiente(hoy(), frecuencia, cadaDias)
	case modo == "vencimiento" && estado == Finalizada && !o.NuevoVence.IsZero():
		proxima = o.NuevoVence
	}
	if !proxima.IsZero() {
		if _, err := tx.Exec(ctx, `UPDATE cumplimiento_obligaciones SET proxima=$2 WHERE id=$1`, o.ObligacionID, proxima); err != nil {
			return err
		}
	}
	if detalle != "" {
		detalle += " · "
	}
	return historial(ctx, tx, empresa, o.ID, usuario, accion, detalle+"sello "+h[:16])
}

// Corregir opens a new order that corrects a closed one, which stays as
// it was: a closed order is never edited.
func (s *Service) Corregir(ctx context.Context, empresa, usuario int, id int64, motivo string) (int64, error) {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return 0, contab.ValidationError{"indique qué se corrige"}
	}
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return 0, err
	}
	if o.Abierta() {
		return 0, contab.ValidationError{"la orden aún está abierta: corríjala directamente"}
	}
	b, err := s.Obligacion(ctx, empresa, o.ObligacionID)
	if err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	nuevo, err := crearOrden(ctx, tx, empresa, usuario, b, hoy().AddDate(0, 0, 7), "manual", id, "corrige "+o.Folio()+": "+motivo)
	if err != nil {
		return 0, err
	}
	var folio int
	tx.QueryRow(ctx, `SELECT numero FROM cumplimiento_ordenes WHERE id=$1`, nuevo).Scan(&folio)
	if err := historial(ctx, tx, empresa, id, usuario, "corregida", fmt.Sprintf("por CU-%06d: %s", folio, motivo)); err != nil {
		return 0, err
	}
	return nuevo, tx.Commit(ctx)
}
