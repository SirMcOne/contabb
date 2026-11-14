package hotel

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// ---- ocupación por edades ----

// Ocupantes are the people of a room by age: adults, children and infants
// (who may sleep in a cot and need not count in the capacity).
type Ocupantes struct {
	Adultos, Ninos, Infantes int
}

// Personas adds up the people that take a place: infants only when the
// setup counts them.
func (o Ocupantes) Personas(cfg Config) int {
	n := o.Adultos + o.Ninos
	if cfg.InfanteAforo {
		n += o.Infantes
	}
	return n
}

// ClaseEdad classifies an age in whole years: "adulto", "nino" or
// "infante".
func (c Config) ClaseEdad(edad int) string {
	switch {
	case edad >= c.EdadAdultoDesde:
		return "adulto"
	case edad >= c.EdadNinoDesde:
		return "nino"
	}
	return "infante"
}

// Clasificar counts the adults and the minors of a room by their ages: a
// minor old enough is an adult.
func (c Config) Clasificar(adultos int, edades []int) Ocupantes {
	o := Ocupantes{Adultos: adultos}
	for _, e := range edades {
		switch c.ClaseEdad(e) {
		case "adulto":
			o.Adultos++
		case "nino":
			o.Ninos++
		default:
			o.Infantes++
		}
	}
	return o
}

// Edad is how old someone born on a date is on another, in whole years.
func Edad(nacimiento, dia time.Time) int {
	e := dia.Year() - nacimiento.Year()
	if dia.Month() < nacimiento.Month() || dia.Month() == nacimiento.Month() && dia.Day() < nacimiento.Day() {
		e--
	}
	return e
}

// LeerEdades reads the ages of the minors of a room written as "5, 2".
func LeerEdades(s string) ([]int, error) {
	var edades []int
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		e, err := strconv.Atoi(x)
		if err != nil || e < 0 || e > 17 {
			return nil, contab.ValidationError{"las edades de los menores van como números de 0 a 17 separados por comas: " + s}
		}
		edades = append(edades, e)
	}
	return edades, nil
}

// Adicionales are the people over a room type's base occupancy, and what
// they add per night.
type Adicionales struct {
	Adultos, Ninos, Infantes int
	PorNoche                 money.Amount // with IGV
}

// Acomodar fits the people into a room type: the adults fill the base
// places of adults, the children the base places of adults left free and
// then those of children; the rest are extras (no more than the type's)
// that pay their price per night, and the infants pay theirs. The total
// cannot pass the type's capacity, nor the infants its cots.
func (t Tipo) Acomodar(cfg Config, o Ocupantes) (Adicionales, error) {
	var a Adicionales
	libres := 0
	if o.Adultos > t.Adultos {
		a.Adultos = o.Adultos - t.Adultos
	} else {
		libres = t.Adultos - o.Adultos
	}
	ninos := o.Ninos - min(o.Ninos, libres)
	a.Ninos = ninos - min(ninos, t.Ninos)
	a.Infantes = o.Infantes
	aforo := t.AforoMaximo
	if aforo == 0 {
		aforo = t.Adultos + t.Ninos + t.MaxAdicionales
	}
	switch {
	case a.Adultos+a.Ninos > t.MaxAdicionales:
		return a, contab.ValidationError{fmt.Sprintf("%s admite %d adultos y %d niños, y %d adicionales", t.Descripcion, t.Adultos, t.Ninos, t.MaxAdicionales)}
	case o.Personas(cfg) > aforo:
		return a, contab.ValidationError{fmt.Sprintf("%s admite hasta %d personas", t.Descripcion, aforo)}
	case o.Infantes > t.MaxInfantes:
		return a, contab.ValidationError{fmt.Sprintf("%s admite hasta %d infantes (cunas)", t.Descripcion, t.MaxInfantes)}
	}
	a.PorNoche = money.Amount(a.Adultos)*t.PrecioAdultoAdicional + money.Amount(a.Ninos)*t.PrecioNinoAdicional +
		money.Amount(a.Infantes)*t.PrecioInfante
	return a, nil
}
