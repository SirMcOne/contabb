package plataforma

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"time"

	"contabb/internal/correo"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// VigenciaRespaldo is how recent a downloaded backup must be to schedule
	// a clean-up.
	VigenciaRespaldo = time.Hour
	// EsperaLimpieza is how long a scheduled clean-up waits, so it can still
	// be cancelled.
	EsperaLimpieza = 12 * time.Hour
)

// TablasLimpiadas are a licence's transactions, deleted by a clean-up in
// this order: a table goes before those it references without cascade.
// Every table of the schema is either here or in TablasConservadas.
var TablasLimpiadas = []string{
	"hot_adelantos", "hot_reserva_componentes", "hot_cargos", "hot_estadia_huespedes", "hot_estadias", "hot_reserva_pagos",
	"hot_reserva_promociones", "hot_reserva_noches", "hot_reserva_habitaciones", "hot_reservas", "hot_dias",
	"pos_movimientos", "pos_pagos", "pos_descargos", "pos_ventas", "pos_comandas", "pos_pedido_lineas", "pos_pedidos", "pos_turnos",
	"produccion_consumos", "produccion_ordenes",
	"cumplimiento_archivos", "cumplimiento_checklist", "cumplimiento_asistentes", "cumplimiento_historial", "cumplimiento_acciones",
	"cumplimiento_hallazgos", "cumplimiento_ordenes",
	"guias", "ordenes_venta_canjes", "ordenes_venta_pagos", "ordenes_venta_lineas", "ordenes_venta", "cotizaciones_venta",
	"cobranzas_lineas", "cobranzas", "gestiones_cobranza", "actividades", "oportunidades", "prospectos",
	"retenciones", "programaciones_pago_lineas", "programaciones_pago", "evaluaciones_proveedor",
	"recepciones_lineas", "recepciones", "ordenes_compra_lineas", "ordenes_compra", "cotizaciones_lineas", "cotizaciones",
	"requerimientos_lineas", "requerimientos",
	"inventario_movimientos_lineas", "inventario_movimientos", "inventario_costeos", "tomas_inventario_lineas", "tomas_inventario",
	"planilla_boleta_lineas", "planilla_boletas", "planilla_provisiones", "planilla_tareo", "planilla_procesos",
	"asistencia_marcas", "asistencia_solicitudes", "asistencia_extras",
	"bancos_movimientos", "bancos_extractos", "flujo_partidas", "presupuesto_importes", "presupuestos",
	"letras_eventos", "letras_devengos", "letras", "letras_canjes",
	"activos_depreciacion_cc", "activos_depreciacion", "activos_calculos", "activos_bajas", "activos_retiros", "activo_centros", "activos",
	"unidad_areas", "unidad_reclasificaciones", "unidad_transferencias", "unidad_ventas",
	"garantia_movimientos", "contrato_garantias", "contrato_cuotas", "contrato_conceptos", "contrato_unidades", "contratos",
	"cpe", "sire_tickets", "registros", "comprobante_lineas", "comprobantes", "correlativos", "ia_consultas",
}

// TablasConservadas keep their rows: setup, master data, the platform's and
// the shared reference tables. Electronic series keep their last number
// (SUNAT rejects a number already reported) and so do the voiding
// communications; periodos are reopened and etiqueta_asignaciones lose the
// tags of deleted objects.
var TablasConservadas = []string{
	"activo_categorias", "activos_config", "almacenes", "alquileres_config", "anexos", "asistencia_config",
	"asistencia_horarios", "catalogo_categorias", "centro_costo_destinos", "clientes_credito", "compras_config",
	"compras_cuentas_banco", "contactos", "correlativos_baja", "cpe_plantillas", "cuentas", "cumplimiento_config",
	"cumplimiento_cronograma", "cumplimiento_obligaciones", "empresas", "etiqueta_asignaciones", "etiqueta_dimensiones",
	"etiquetas", "facturacion_config", "hot_calendarios", "hot_config", "hot_habitaciones", "hot_huespedes",
	"hot_paquete_componentes", "hot_paquetes", "hot_planes", "hot_promociones", "hot_restricciones", "hot_tarifas", "hot_tipos",
	"inmueble_cuotas", "inmueble_niveles", "inmuebles", "inventario_config", "laboral_afp", "laboral_bitacora",
	"laboral_feriados", "laboral_parametros", "laboral_quinta_tramos", "laboral_regimenes", "laboral_tablas", "letras_config",
	"licencia_limpiezas", "licencia_pagos", "licencias", "listas_precios", "listas_precios_items", "periodos", "persona_documentos",
	"personas", "planilla_config",
	"plataforma_config", "plataforma_respaldos", "plataforma_sesiones", "plataforma_usuarios", "pos_areas", "pos_cajas",
	"pos_config", "pos_mesas", "productos", "proveedor_cuentas", "receta_insumos", "recetas", "schema_migrations", "series",
	"sesiones", "tablas_generales", "tasas_igv", "tesoreria_config", "tipos_cambio", "tipos_cambio_comercial",
	"trabajador_derechohabientes", "trabajador_periodos", "trabajador_sesiones", "trabajadores", "ubigeos", "unidad_cuotas",
	"unidades", "usuario_empresas", "usuarios", "vendedores", "ventas_config",
}

// PgDump returns a Respaldar that writes pg_dump's custom-format copy of the
// whole database at url. The password goes in the environment, not in the
// command line.
func PgDump(url string) func(ctx context.Context, w io.Writer) error {
	return func(ctx context.Context, w io.Writer) error {
		c, err := pgconn.ParseConfig(url)
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "pg_dump", "-Fc", "--no-password")
		cmd.Env = append(os.Environ(), "PGHOST="+c.Host, "PGPORT="+strconv.Itoa(int(c.Port)), "PGUSER="+c.User,
			"PGPASSWORD="+c.Password, "PGDATABASE="+c.Database)
		var errOut limitado
		cmd.Stdout, cmd.Stderr = w, &errOut
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("pg_dump: %v %s", err, errOut.b)
		}
		return nil
	}
}

// limitado keeps the first KB of pg_dump's messages.
type limitado struct{ b []byte }

func (l *limitado) Write(p []byte) (int, error) {
	if n := 1024 - len(l.b); n > 0 {
		l.b = append(l.b, p[:min(n, len(p))]...)
	}
	return len(p), nil
}

// contador counts what goes through it.
type contador struct {
	w io.Writer
	n int64
}

func (c *contador) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// Respaldo writes the whole database to w and, when it is complete, records
// that usuario downloaded it.
func (s *Service) Respaldo(ctx context.Context, usuario int, w io.Writer) error {
	if s.Respaldar == nil {
		return errors.New("el servidor no tiene configurada la copia de la base")
	}
	c := &contador{w: w}
	if err := s.Respaldar(ctx, c); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO plataforma_respaldos (usuario_id, bytes) VALUES ($1, $2)`, usuario, c.n)
	return err
}

// Limpieza is a licence's scheduled, cancelled or executed clean-up.
type Limpieza struct {
	ID                          int
	Creado, EjecutarEn          time.Time
	ProgramadaPor, CanceladaPor string
	Cancelada, Ejecutada        *time.Time
	Error                       string
	RespaldoCreado              time.Time
}

// Pendiente tells whether it is still waiting.
func (l Limpieza) Pendiente() bool { return l.Cancelada == nil && l.Ejecutada == nil }

// UltimoRespaldo is when the last backup was downloaded (nil: never).
func (s *Service) UltimoRespaldo(ctx context.Context) (*time.Time, error) {
	var t *time.Time
	err := s.pool.QueryRow(ctx, `SELECT max(creado) FROM plataforma_respaldos`).Scan(&t)
	return t, err
}

// Limpiezas lists a licence's clean-ups, the latest first.
func (s *Service) Limpiezas(ctx context.Context, licencia int) ([]Limpieza, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.id, l.creado, l.ejecutar_en, COALESCE(p.nombre, ''), COALESCE(c.nombre, ''), l.cancelada,
		l.ejecutada, l.error, r.creado
		FROM licencia_limpiezas l JOIN plataforma_respaldos r ON r.id = l.respaldo_id
		LEFT JOIN plataforma_usuarios p ON p.id = l.programada_por LEFT JOIN plataforma_usuarios c ON c.id = l.cancelada_por
		WHERE l.licencia_id = $1 ORDER BY l.id DESC`, licencia)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Limpieza])
}

// ProgramarLimpieza schedules the clean-up of a licence EsperaLimpieza after
// ahora. It needs a backup downloaded within VigenciaRespaldo and no other
// pending clean-up.
func (s *Service) ProgramarLimpieza(ctx context.Context, licencia, usuario int, ahora time.Time) (Limpieza, error) {
	var respaldo int
	err := s.pool.QueryRow(ctx, `SELECT id FROM plataforma_respaldos WHERE creado >= $1 ORDER BY id DESC LIMIT 1`,
		ahora.Add(-VigenciaRespaldo)).Scan(&respaldo)
	if errors.Is(err, pgx.ErrNoRows) {
		return Limpieza{}, errors.New("descargue el respaldo de la base antes de programar la limpieza (debe tener menos de una hora)")
	} else if err != nil {
		return Limpieza{}, err
	}
	var id int
	err = s.pool.QueryRow(ctx, `INSERT INTO licencia_limpiezas (licencia_id, respaldo_id, programada_por, ejecutar_en)
		VALUES ($1, $2, $3, $4) RETURNING id`, licencia, respaldo, usuario, ahora.Add(EsperaLimpieza)).Scan(&id)
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Limpieza{}, errors.New("la licencia ya tiene una limpieza programada")
	} else if err != nil {
		return Limpieza{}, err
	}
	l, err := s.limpieza(ctx, licencia, id)
	if err == nil {
		s.avisarLimpieza(ctx, licencia, "programada", fmt.Sprintf("Se programó la limpieza de los datos de la licencia para el %s (hora de Lima). "+
			"Se borrarán los movimientos de todas sus empresas: asientos, comprobantes, ventas, compras, punto de venta, hotel, planillas, "+
			"activos fijos, contratos de alquiler, presupuestos, CRM y cumplimiento. Se conservan las empresas, los usuarios, el plan de cuentas, "+
			"la configuración y los maestros. Hasta esa hora se puede cancelar.", lima(l.EjecutarEn)))
	}
	return l, err
}

// CancelarLimpieza cancels a licence's pending clean-up.
func (s *Service) CancelarLimpieza(ctx context.Context, licencia, usuario int) error {
	tag, err := s.pool.Exec(ctx, `UPDATE licencia_limpiezas SET cancelada = now(), cancelada_por = $2
		WHERE licencia_id = $1 AND cancelada IS NULL AND ejecutada IS NULL`, licencia, usuario)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("la licencia no tiene una limpieza pendiente")
	}
	s.avisarLimpieza(ctx, licencia, "cancelada", "Se canceló la limpieza programada de los datos de la licencia. No se borró nada.")
	return nil
}

func (s *Service) limpieza(ctx context.Context, licencia, id int) (Limpieza, error) {
	ls, err := s.Limpiezas(ctx, licencia)
	if err != nil {
		return Limpieza{}, err
	}
	for _, l := range ls {
		if l.ID == id {
			return l, nil
		}
	}
	return Limpieza{}, pgx.ErrNoRows
}

// EjecutarLimpiezas runs the clean-ups whose time has come.
func (s *Service) EjecutarLimpiezas(ctx context.Context, ahora time.Time) {
	rows, err := s.pool.Query(ctx, `SELECT id, licencia_id FROM licencia_limpiezas
		WHERE cancelada IS NULL AND ejecutada IS NULL AND error = '' AND ejecutar_en <= $1`, ahora)
	if err != nil {
		log.Printf("limpiezas: %v", err)
		return
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Licencia int }])
	if err != nil {
		log.Printf("limpiezas: %v", err)
		return
	}
	for _, x := range due {
		if err := s.Limpiar(ctx, x.ID, x.Licencia); err != nil {
			log.Printf("limpieza %d de la licencia %d: %v", x.ID, x.Licencia, err)
			s.pool.Exec(ctx, `UPDATE licencia_limpiezas SET error = $2 WHERE id = $1`, x.ID, err.Error())
			continue
		}
		s.avisarLimpieza(ctx, x.Licencia, "ejecutada", "Se borraron los movimientos de la licencia según lo programado. "+
			"Las empresas, los usuarios, el plan de cuentas, la configuración y los maestros se conservan.")
	}
}

// Limpiar deletes a licence's transactions in one transaction and marks the
// clean-up id executed. It runs through the owner's connection, which is
// not bound by the row security, so every statement names the licence.
func (s *Service) Limpiar(ctx context.Context, id, licencia int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var pendiente bool
	if err := tx.QueryRow(ctx, `SELECT cancelada IS NULL AND ejecutada IS NULL FROM licencia_limpiezas
		WHERE id = $1 AND licencia_id = $2 FOR UPDATE`, id, licencia).Scan(&pendiente); err != nil {
		return err
	}
	if !pendiente {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM etiqueta_asignaciones WHERE licencia_id = $1 AND objeto IN ('activo', 'letra')`, licencia); err != nil {
		return err
	}
	for _, t := range TablasLimpiadas {
		if _, err := tx.Exec(ctx, `DELETE FROM `+pgx.Identifier{t}.Sanitize()+` WHERE licencia_id = $1`, licencia); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE periodos SET cerrado = false WHERE licencia_id = $1 AND cerrado`, licencia); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE licencia_limpiezas SET ejecutada = now() WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Limpiador runs EjecutarLimpiezas every minute until ctx ends.
func (s *Service) Limpiador(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.EjecutarLimpiezas(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// avisarLimpieza mails the licence's contact; without a contact or a mail
// account it only logs.
func (s *Service) avisarLimpieza(ctx context.Context, licencia int, que, texto string) {
	l, err := s.Licencia(ctx, licencia)
	if err != nil {
		log.Printf("aviso de limpieza %s, licencia %d: %v", que, licencia, err)
		return
	}
	c, err := s.Config(ctx)
	if err != nil || c.SMTPServidor == "" || l.ContactoCorreo == "" {
		log.Printf("limpieza %s de la licencia %s: sin correo para avisar", que, l.Codigo)
		return
	}
	cuerpo := `<div style="font-family:Arial,sans-serif;font-size:15px;line-height:1.5;color:#0f1b2d"><p>Licencia ` +
		html.EscapeString(l.Codigo+" · "+l.Nombre) + `</p><p>` + html.EscapeString(texto) + `</p></div>`
	if err := s.Enviar(ctx, c.Correo(), correo.Mensaje{Para: []string{l.ContactoCorreo}, ResponderA: c.AvisoCorreo,
		Asunto: "contabb: limpieza de datos " + que, HTML: cuerpo}); err != nil {
		log.Printf("aviso de limpieza %s, licencia %s: %v", que, l.Codigo, err)
	}
}

func lima(t time.Time) string { return t.In(time.FixedZone("PET", -5*3600)).Format("02/01/2006 15:04") }
