package letras

import (
	"context"
	"time"

	"contabb/internal/money"
)

// Tramos of the aging: bills not yet due by days left, and overdue ones by
// days past due.
var Tramos = []string{"0-30", "31-60", "61-90", "91-120", "+120"}

func tramo(dias int) int {
	switch {
	case dias <= 30:
		return 0
	case dias <= 60:
		return 1
	case dias <= 90:
		return 2
	case dias <= 120:
		return 3
	}
	return 4
}

// FilaAntiguedad is a customer's or supplier's bills owed, by tramo.
type FilaAntiguedad struct {
	AnexoCodigo string
	AnexoNombre string
	PorVencer   [5]money.Amount
	Vencidas    [5]money.Amount
	Descuento   money.Amount // receivables discounted: contingent liability with the bank
	Total       money.Amount
	Letras      int
}

func (f *FilaAntiguedad) sumar(o FilaAntiguedad) {
	for i := range f.PorVencer {
		f.PorVencer[i] += o.PorVencer[i]
		f.Vencidas[i] += o.Vencidas[i]
	}
	f.Descuento += o.Descuento
	f.Total += o.Total
	f.Letras += o.Letras
}

// TotalVencidas adds the overdue tramos.
func (f FilaAntiguedad) TotalVencidas() money.Amount {
	var t money.Amount
	for _, v := range f.Vencidas {
		t += v
	}
	return t
}

// Antiguedad is the aging of the bills owed at corte, by customer or
// supplier: not yet due by days left, overdue by days past due. Discounted
// receivables are owed by the customer to the bank: they go apart, as the
// company's contingent risk until the customer pays.
func (s *Service) Antiguedad(ctx context.Context, empresa int, tipo string, corte time.Time, etiqueta int) ([]FilaAntiguedad, FilaAntiguedad, error) {
	list, err := s.Letras(ctx, empresa, Filtro{Tipo: tipo, Estado: "pendientes", Etiqueta: etiqueta})
	if err != nil {
		return nil, FilaAntiguedad{}, err
	}
	var out []FilaAntiguedad
	pos := map[string]int{}
	var total FilaAntiguedad
	for _, l := range list {
		if l.FechaGiro.After(corte) {
			continue
		}
		i, ok := pos[l.AnexoCodigo]
		if !ok {
			i = len(out)
			pos[l.AnexoCodigo] = i
			out = append(out, FilaAntiguedad{AnexoCodigo: l.AnexoCodigo, AnexoNombre: l.AnexoNombre})
		}
		var f FilaAntiguedad
		f.Letras = 1
		f.Total = l.Importe
		if l.Estado == Descuento {
			f.Descuento = l.Importe
		} else if d := l.DiasVencida(corte); d > 0 {
			f.Vencidas[tramo(d)] = l.Importe
		} else {
			f.PorVencer[tramo(-d)] = l.Importe
		}
		out[i].sumar(f)
		total.sumar(f)
	}
	return out, total, nil
}

// Alerta is a receivable to watch: overdue and not protested (with the
// days left to protest it), or about to fall due.
type Alerta struct {
	Letra
	Dias          int // past due (negative: days left)
	PlazoProtesto time.Time
	Vencido       bool // the term to protest has passed
}

// PorProtestar lists the receivables overdue at corte that were neither
// paid, renewed, discounted nor protested, with the term to protest them
// (DiasProtesto after falling due), and those falling due within dias.
func (s *Service) PorProtestar(ctx context.Context, empresa int, corte time.Time, dias int) (vencidas, proximas []Alerta, err error) {
	list, err := s.Letras(ctx, empresa, Filtro{Tipo: Cobrar, Estado: "pendientes"})
	if err != nil {
		return nil, nil, err
	}
	for _, l := range list {
		if l.Estado == Descuento || l.Estado == Protestada {
			continue
		}
		d := l.DiasVencida(corte)
		a := Alerta{Letra: l, Dias: d, PlazoProtesto: l.Vencimiento.AddDate(0, 0, DiasProtesto)}
		switch {
		case d > 0:
			a.Vencido = corte.After(a.PlazoProtesto)
			vencidas = append(vencidas, a)
		case -d <= dias:
			proximas = append(proximas, a)
		}
	}
	return vencidas, proximas, nil
}

// FilaDevengo is a bill's interest: deferred at the exchange or renewal,
// recognised when it fell due (or was renewed), pending otherwise.
type FilaDevengo struct {
	Letra
	Devengado money.Amount
	Pendiente money.Amount
}

// CuadroDevengo lists the bills of a kind with interest, given up to
// corte: the pending total equals the balance of the deferred interest
// account (37 for payables, 49 for receivables).
func (s *Service) CuadroDevengo(ctx context.Context, empresa int, tipo string, corte time.Time) ([]FilaDevengo, FilaDevengo, error) {
	list, err := s.Letras(ctx, empresa, Filtro{Tipo: tipo})
	if err != nil {
		return nil, FilaDevengo{}, err
	}
	var out []FilaDevengo
	var total FilaDevengo
	for _, l := range list {
		if l.Interes == 0 || l.FechaGiro.After(corte) {
			continue
		}
		f := FilaDevengo{Letra: l}
		if l.Devengado {
			f.Devengado = l.Interes
		} else {
			f.Pendiente = l.Interes
		}
		out = append(out, f)
		total.Interes += l.Interes
		total.Devengado += f.Devengado
		total.Pendiente += f.Pendiente
	}
	return out, total, nil
}

// InteresMoratorio is the late interest of a bill paid at fecha at the
// company's late rate tea, from its due date.
func InteresMoratorio(l Letra, fecha time.Time, tea money.Rate) money.Amount {
	d := l.DiasVencida(fecha)
	if d <= 0 {
		return 0
	}
	return InteresSobre(l.Importe, tea, d)
}
