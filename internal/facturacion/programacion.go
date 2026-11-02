package facturacion

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"contabb/internal/contab"
	"contabb/internal/db"
)

// zonaPeru is Peru's time (UTC-5 all year): schedules are typed and shown
// in it.
var zonaPeru = time.FixedZone("PET", -5*60*60)

// PlazoEnvio is the number of calendar days SUNAT allows between the issue
// date and the sending of a voucher.
const PlazoEnvio = 3

// LeerHora reads a schedule typed as "2006-01-02T15:04" in Peru's time.
func LeerHora(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02T15:04", s, zonaPeru)
	if err != nil {
		return time.Time{}, contab.ValidationError{"indique la fecha y la hora del envío"}
	}
	return t, nil
}

// Programar schedules the sending of a draft; it is numbered and sent when
// the time comes, as if Emitir had been pressed then.
func (s *Service) Programar(ctx context.Context, empresa, usuario int, id int64, cuando time.Time) error {
	d, err := s.Documento(ctx, empresa, id)
	if err != nil {
		return err
	}
	if d.Estado != Borrador {
		return contab.ValidationError{"el comprobante ya fue enviado"}
	}
	cfg, err := s.Config(ctx, empresa)
	if err != nil {
		return err
	}
	if _, err := s.canal(cfg); err != nil {
		return err
	}
	emision, err := time.ParseInLocation("2006-01-02", d.Datos.FechaEmision, zonaPeru)
	if err != nil {
		return contab.ValidationError{"el comprobante no tiene fecha de emisión"}
	}
	limite := emision.AddDate(0, 0, PlazoEnvio+1) // until the end of the last day
	switch {
	case !cuando.After(time.Now()):
		return contab.ValidationError{"la fecha y hora del envío ya pasaron"}
	case cuando.Before(emision):
		return contab.ValidationError{"no se puede enviar antes de la fecha de emisión " + emision.Format("02/01/2006")}
	case !cuando.Before(limite):
		return contab.ValidationError{"SUNAT recibe el comprobante hasta " + limite.Add(-time.Minute).Format("02/01/2006") +
			" (" + strconv.Itoa(PlazoEnvio) + " días desde la emisión)"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE cpe SET envio_programado=$3, programado_por=$4, modificado=now()
		WHERE id=$1 AND empresa_id=$2 AND estado=$5`, id, empresa, cuando, nullUsuario(usuario), Borrador)
	return err
}

// Desprogramar cancels a scheduled sending.
func (s *Service) Desprogramar(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE cpe SET envio_programado=NULL, programado_por=NULL, modificado=now()
		WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// EnviarProgramados sends the drafts whose time has come, licence by
// licence. A failure is written on the voucher, which stays a draft without
// schedule so it is not retried blindly.
func (s *Service) EnviarProgramados(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM licencias WHERE activo`)
	if err != nil {
		log.Printf("envíos programados: %v", err)
		return
	}
	var licencias []int
	for rows.Next() {
		var id int
		rows.Scan(&id)
		licencias = append(licencias, id)
	}
	rows.Close()
	for _, lic := range licencias {
		lctx := db.ConLicencia(ctx, lic)
		for {
			var id int64
			var empresa int
			var usuario *int
			// claim one voucher at a time: the schedule is cleared before sending
			err := s.pool.QueryRow(lctx, `UPDATE cpe SET envio_programado=NULL
				WHERE id = (SELECT id FROM cpe WHERE estado=$1 AND envio_programado <= now() ORDER BY envio_programado, id LIMIT 1
					FOR UPDATE SKIP LOCKED)
				RETURNING id, empresa_id, programado_por`, Borrador).Scan(&id, &empresa, &usuario)
			if err != nil {
				break // nothing due (or the query failed: next round)
			}
			u := 0
			if usuario != nil {
				u = *usuario
			}
			aviso, err := s.Emitir(lctx, empresa, u, id)
			if err != nil {
				msg := err.Error()
				var verr contab.ValidationError
				if errors.As(err, &verr) {
					msg = verr.Error()
				}
				s.pool.Exec(lctx, `UPDATE cpe SET sunat_descripcion=$3, programado_por=NULL WHERE id=$1 AND empresa_id=$2`,
					id, empresa, "El envío programado falló: "+msg)
				log.Printf("envío programado del comprobante %d: %v", id, err)
				continue
			}
			s.pool.Exec(lctx, `UPDATE cpe SET programado_por=NULL WHERE id=$1 AND empresa_id=$2`, id, empresa)
			if aviso != "" {
				log.Printf("envío programado del comprobante %d: %s", id, aviso)
			}
		}
	}
}

// Programador runs EnviarProgramados every minute until ctx ends.
func (s *Service) Programador(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.EnviarProgramados(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
