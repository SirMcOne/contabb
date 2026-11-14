package hotel

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
)

// ---- limpieza ----

// EstadosLimpieza are a room's cleaning states, in the order the board
// shows them.
var EstadosLimpieza = []string{"sucia", "inspeccion", "limpia", "mantenimiento"}

var NombreLimpieza = map[string]string{"limpia": "Limpia", "sucia": "Sucia", "inspeccion": "Por inspeccionar", "mantenimiento": "En mantenimiento"}

// EstadoHabitacion is a room on the housekeeping board: its cleaning state,
// who cleans it and whether it is occupied, arriving or leaving today.
type EstadoHabitacion struct {
	ID                 int
	Numero, Piso, Tipo string
	Estado             string
	Camarera, Nota     string
	Cambio             *time.Time // the last change of state
	Usuario            string     // who made it
	Bloqueada          bool       // out of order today
	EstadiaID          int64      // the stay in house, if any
	Huesped            string
	SaleHoy            bool // the stay in house is due to leave today (or before)
	LlegaHoy           bool // a booking assigned to the room arrives today
}

// Limpieza is the housekeeping board: every active room by floor and
// number.
func (s *Service) Limpieza(ctx context.Context, empresa int) ([]EstadoHabitacion, error) {
	hoy := Hoy()
	rows, err := s.pool.Query(ctx, `SELECT h.id, h.numero, h.piso, t.codigo, h.estado_limpieza, h.camarera, h.limpieza_nota, h.limpieza_cambio,
			COALESCE(u.alias, ''), COALESCE(h.bloqueo_desde <= $2 AND h.bloqueo_hasta >= $2, false), COALESCE(e.id, 0),
			COALESCE((SELECT trim(g.nombres || ' ' || g.apellidos) FROM hot_estadia_huespedes x JOIN hot_huespedes g ON g.id = x.huesped_id
				WHERE x.estadia_id = e.id ORDER BY x.titular DESC, g.nombres LIMIT 1), ''),
			COALESCE(e.salida_prevista <= $2, false),
			EXISTS (SELECT 1 FROM hot_reserva_habitaciones l JOIN hot_reservas r ON r.id = l.reserva_id
				WHERE l.habitacion_id = h.id AND r.llegada = $2 AND r.estado IN ('tentativa', 'confirmada', 'en_casa')
					AND NOT EXISTS (SELECT 1 FROM hot_estadias x WHERE x.reserva_id = r.id AND x.reserva_linea = l.linea))
		FROM hot_habitaciones h JOIN hot_tipos t ON t.id = h.tipo_id LEFT JOIN usuarios u ON u.id = h.limpieza_usuario_id
			LEFT JOIN hot_estadias e ON e.habitacion_id = h.id AND e.estado = 'en_casa'
		WHERE h.empresa_id=$1 AND h.activo ORDER BY h.piso, h.numero`, empresa, hoy)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EstadoHabitacion])
}

// CambioLimpieza is what housekeeping says of a room: its new state, who
// cleans it and a note.
type CambioLimpieza struct {
	Habitacion     int
	Estado         string
	Camarera, Nota string
}

// CambiarLimpieza sets a room's cleaning state, its maid and its note.
func (s *Service) CambiarLimpieza(ctx context.Context, empresa, usuario int, c CambioLimpieza) error {
	if !slices.Contains(EstadosLimpieza, c.Estado) {
		return contab.ValidationError{"elija el estado de limpieza"}
	}
	t, err := s.pool.Exec(ctx, `UPDATE hot_habitaciones SET camarera=$4, limpieza_nota=$5,
			limpieza_cambio = CASE WHEN estado_limpieza = $3 THEN limpieza_cambio ELSE now() END,
			limpieza_usuario_id = CASE WHEN estado_limpieza = $3 THEN limpieza_usuario_id ELSE NULLIF($6, 0) END,
			estado_limpieza=$3
		WHERE id=$1 AND empresa_id=$2`, c.Habitacion, empresa, c.Estado, strings.TrimSpace(c.Camarera), strings.TrimSpace(c.Nota), usuario)
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return contab.ValidationError{"la habitación no existe"}
	}
	return nil
}
