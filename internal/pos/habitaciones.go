package pos

import (
	"context"
	"fmt"
	"strings"

	"contabb/internal/localization/pe/cpe"
	"contabb/internal/money"

	"github.com/jackc/pgx/v5"
)

// ---- cargo a habitación ----

// MedioHabitacion is what a hotel guest signs to the room's folio: it gets
// no receipt, the check-out invoices and charges it.
const MedioHabitacion = "habitacion"

// Habitacion is a hotel stay in house a till can charge to, with the
// customer of the folio charged.
type Habitacion struct {
	EstadiaID                 int64
	Estadia                   string // its code, E-000123
	Habitacion                string // the room's number
	Huesped                   string // the main guest
	Folio                     string // A (who pays the stay) or B (the guest)
	ClienteDoc, ClienteNombre string
}

// Habitaciones is the hotel as the till sees it: the stays in house and
// the charge of a sales order to one's folio, inside the sale's
// transaction.
type Habitaciones interface {
	HabitacionesPOS(ctx context.Context, empresa int) ([]Habitacion, error)
	HabitacionPOS(ctx context.Context, empresa int, estadia int64, folio string) (Habitacion, error)
	CargarPOS(ctx context.Context, tx pgx.Tx, empresa, usuario int, estadia, orden int64, folio, descripcion string, importe money.Amount) error
}

// UsarHabitaciones lets the tills charge sales to the hotel's rooms.
func (s *Service) UsarHabitaciones(h Habitaciones) { s.hab = h }

// EstadiasEnCasa lists the stays a till can charge to: none if the till
// does not charge to rooms.
func (s *Service) EstadiasEnCasa(ctx context.Context, empresa int, c Caja) ([]Habitacion, error) {
	if !c.CargoHabitacion || s.hab == nil {
		return nil, nil
	}
	return s.hab.HabitacionesPOS(ctx, empresa)
}

// resumenItems describes a sale's items in a line: what and how many.
func resumenItems(items []cpe.Item) string {
	var l []string
	for _, it := range items {
		d := it.Descripcion
		n := it.Cantidad
		if strings.Contains(n, ".") {
			n = strings.TrimRight(strings.TrimRight(n, "0"), ".")
		}
		if n != "1" {
			d += " x" + n
		}
		l = append(l, d)
	}
	s := strings.Join(l, ", ")
	if r := []rune(s); len(r) > 150 {
		s = string(r[:147]) + "…"
	}
	if s == "" {
		s = fmt.Sprintf("%d productos", len(items))
	}
	return s
}
