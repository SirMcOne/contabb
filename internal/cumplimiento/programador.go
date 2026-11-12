package cumplimiento

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/correo"
	"contabb/internal/db"
)

// Programador opens the orders that come due and sends the notices, every
// hour (both are idempotent within a day).
func (s *Service) Programador(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		s.Procesar(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Procesar runs the day's work for every active licence and company.
func (s *Service) Procesar(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM licencias WHERE activo`)
	if err != nil {
		log.Printf("cumplimientos: %v", err)
		return
	}
	licencias, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		log.Printf("cumplimientos: %v", err)
		return
	}
	for _, lic := range licencias {
		lctx := db.ConLicencia(ctx, lic)
		rows, err := s.pool.Query(lctx, `SELECT DISTINCT empresa_id FROM cumplimiento_obligaciones WHERE activa`)
		if err != nil {
			continue
		}
		empresas, _ := pgx.CollectRows(rows, pgx.RowTo[int])
		for _, e := range empresas {
			if _, err := s.Generar(lctx, e, hoy()); err != nil {
				log.Printf("cumplimientos de la empresa %d: %v", e, err)
			}
			if _, err := s.Avisar(lctx, e, hoy()); err != nil {
				log.Printf("avisos de cumplimientos de la empresa %d: %v", e, err)
			}
		}
	}
}

// maxPeriodos caps the orders opened at once for an obligation behind
// schedule: each missed period is an order of its own.
const maxPeriodos = 12

// Generar opens the orders of the active obligations whose due date, less
// their anticipation, has come by hoy, one per due date. Obligations on
// fixed dates move to their next date; the others wait for their order to
// close. It returns how many it opened.
func (s *Service) Generar(ctx context.Context, empresa int, hoy time.Time) (int, error) {
	list, err := s.Obligaciones(ctx, empresa, FiltroObligaciones{SoloActivas: true})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, b := range list {
		if b.Proxima.IsZero() {
			continue
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		proxima, creadas, llego := b.Proxima, 0, false
		for i := 0; i < maxPeriodos && !proxima.IsZero() && !proxima.AddDate(0, 0, -b.Anticipacion).After(hoy); i++ {
			llego = true
			var existe bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cumplimiento_ordenes WHERE obligacion_id=$1 AND vence=$2)`,
				b.ID, proxima).Scan(&existe); err != nil {
				tx.Rollback(ctx)
				return n, err
			}
			if !existe {
				if _, err := crearOrden(ctx, tx, empresa, 0, b, proxima, "auto", 0, ""); err != nil {
					tx.Rollback(ctx)
					return n, err
				}
				creadas++
			}
			if b.Modo == "sunat" {
				// the next due date of SUNAT's schedule; none loaded yet: unscheduled
				siguienteFecha := time.Time{}
				if d, err := s.digitoRUC(ctx, tx, empresa); err == nil {
					if v, ok := siguienteSunat(ctx, tx, b.Cronograma, d, proxima, false); ok {
						siguienteFecha = v.Fecha
					}
				}
				proxima = siguienteFecha
				continue
			}
			if b.Modo != "calendario" || b.Frecuencia == "unica" {
				break
			}
			proxima = siguiente(proxima, b.Frecuencia, b.CadaDias)
		}
		if b.Frecuencia == "unica" && llego {
			// a single obligation is done once its order exists
			proxima = time.Time{}
		}
		if !proxima.Equal(b.Proxima) {
			if _, err := tx.Exec(ctx, `UPDATE cumplimiento_obligaciones SET proxima=$2 WHERE id=$1`, b.ID, nullFecha(proxima)); err != nil {
				tx.Rollback(ctx)
				return n, err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n += creadas
	}
	return n, nil
}

var avisoCorreo = template.Must(template.New("aviso").Funcs(template.FuncMap{
	"fecha": func(t time.Time) string { return t.Format("02/01/2006") },
}).Parse(`<!doctype html>
<html lang="es"><body style="font-family:Arial,Helvetica,sans-serif;color:#1f2933;max-width:640px;margin:0 auto;padding:16px">
<p>Cumplimientos de <strong>{{.Empresa}}</strong> que requieren atención:</p>
<table style="border-collapse:collapse;font-size:14px;width:100%">
<tr style="text-align:left;color:#52606d"><th style="padding:4px 8px">Orden</th><th style="padding:4px 8px">Obligación</th>
<th style="padding:4px 8px">Vence</th><th style="padding:4px 8px">Responsable</th><th style="padding:4px 8px">Estado</th></tr>
{{range .Ordenes}}<tr style="border-top:1px solid #e4e7eb{{if .Vencida}};color:#b42318{{end}}">
<td style="padding:4px 8px">{{.Folio}}</td><td style="padding:4px 8px">{{.Titulo}}</td><td style="padding:4px 8px">{{fecha .Vence}}{{if .Vencida}} (vencida){{end}}</td>
<td style="padding:4px 8px">{{.Responsable}}</td><td style="padding:4px 8px">{{.EstadoNombre}}</td></tr>{{end}}
</table>
<p style="color:#52606d;font-size:12px">Aviso automático de contabb · Cumplimientos.</p>
</body></html>`))

// Avisar mails the open orders that need attention: once when they come
// within the notice days, once when they fall due, and then weekly while
// overdue. Each address gets one digest. It returns how many orders it
// reported.
func (s *Service) Avisar(ctx context.Context, empresa int, hoy time.Time) (int, error) {
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return 0, err
	}
	rows, err := s.pool.Query(ctx, ordenSelect+` WHERE o.empresa_id=$1 AND o.estado NOT IN ('finalizada', 'no_aplica')
			AND o.vence <= $2::date + $3::integer
			AND (o.avisada IS NULL OR o.vence < $2 AND (o.avisada < o.vence OR o.avisada <= $2::date - 7))
		ORDER BY o.vence, o.numero`, empresa, hoy, cfg.DiasAviso)
	if err != nil {
		return 0, err
	}
	ordenes, err := pgx.CollectRows(rows, scanOrden)
	if err != nil || len(ordenes) == 0 {
		return 0, err
	}
	extra := map[int64]string{}
	rows, err = s.pool.Query(ctx, `SELECT id, correos FROM cumplimiento_obligaciones WHERE empresa_id=$1 AND correos <> ''`, empresa)
	if err == nil {
		for rows.Next() {
			var id int64
			var c string
			rows.Scan(&id, &c)
			extra[id] = c
		}
		rows.Close()
	}
	porCorreo := map[string][]aviso{}
	general, _ := correo.Direcciones(cfg.Correos)
	for _, o := range ordenes {
		para := append([]string(nil), general...)
		if c, err := correo.Direcciones(extra[o.ObligacionID]); err == nil {
			para = append(para, c...)
		}
		for _, p := range para {
			porCorreo[strings.ToLower(p)] = append(porCorreo[strings.ToLower(p)], aviso{o, NombreEstado(o.Estado)})
		}
	}
	if len(porCorreo) > 0 {
		cuenta, err := s.fac.CuentaCorreo(ctx, empresa)
		if err != nil {
			return 0, err
		}
		if !cuenta.Configurado() {
			return 0, fmt.Errorf("no hay cuenta de correo para enviar los avisos")
		}
		var nombreEmpresa string
		s.pool.QueryRow(ctx, `SELECT nombre FROM empresas WHERE id=$1`, empresa).Scan(&nombreEmpresa)
		destinos := make([]string, 0, len(porCorreo))
		for d := range porCorreo {
			destinos = append(destinos, d)
		}
		sort.Strings(destinos)
		for _, d := range destinos {
			var b strings.Builder
			if err := avisoCorreo.Execute(&b, map[string]any{"Empresa": nombreEmpresa, "Ordenes": porCorreo[d]}); err != nil {
				return 0, err
			}
			m := correo.Mensaje{Para: []string{d}, Asunto: fmt.Sprintf("Cumplimientos por atender: %d", len(porCorreo[d])), HTML: b.String()}
			if err := s.enviar(ctx, cuenta, m); err != nil {
				return 0, err
			}
		}
	}
	// marked even without addresses, so the board alone is the notice
	ids := make([]int64, len(ordenes))
	for i, o := range ordenes {
		ids[i] = o.ID
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cumplimiento_ordenes SET avisada=$2 WHERE id = ANY($1)`, ids, hoy); err != nil {
		return 0, err
	}
	return len(ordenes), nil
}

// aviso is an order in a notice.
type aviso struct {
	Orden
	EstadoNombre string
}
