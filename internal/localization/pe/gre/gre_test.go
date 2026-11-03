package gre

import (
	"strings"
	"testing"
)

const rucEmisor = "20101710913"

func valida() Guia {
	return Guia{Serie: "t001", FechaEmision: "2026-11-03", FechaTraslado: "2026-11-04", DestinatarioTipoDoc: "6",
		DestinatarioDoc: "20100070970", DestinatarioNombre: "CLIENTE S.A.", Motivo: "01", Modalidad: Privado, Peso: "12.5",
		Placa: "abc-123", Conductor: Conductor{TipoDoc: "1", Doc: "12345678", Nombres: "Juan", Apellidos: "Pérez", Licencia: "q12345678"},
		Partida: Punto{Ubigeo: "150101", Direccion: "av. lima 1"}, Llegada: Punto{Ubigeo: "040101", Direccion: "calle 2"},
		Items: []Item{{Descripcion: "CAJAS", Cantidad: "10"}}}
}

func TestValidar(t *testing.T) {
	g := valida()
	if err := Validar(&g, rucEmisor); err != nil {
		t.Fatal(err)
	}
	if g.Serie != "T001" || g.Placa != "ABC123" || g.Conductor.Licencia != "Q12345678" || g.Items[0].Unidad != "NIU" || g.UnidadPeso != "KGM" {
		t.Errorf("not normalized: %+v", g)
	}

	casos := map[string]func(*Guia){
		"empieza con T":                 func(g *Guia) { g.Serie = "F001" },
		"anterior a la emisión":         func(g *Guia) { g.FechaTraslado = "2026-11-02" },
		"describa el motivo":            func(g *Guia) { g.Motivo = "13" },
		"RUC del destinatario":          func(g *Guia) { g.DestinatarioDoc = "20100070971" },
		"peso bruto":                    func(g *Guia) { g.Peso = "0" },
		"placa":                         func(g *Guia) { g.Placa = "" },
		"licencia del conductor":        func(g *Guia) { g.Conductor.Licencia = "" },
		"punto de llegada":              func(g *Guia) { g.Llegada.Ubigeo = "1501" },
		"al menos un bien":              func(g *Guia) { g.Items = nil },
		"cantidad mayor que cero":       func(g *Guia) { g.Items[0].Cantidad = "-1" },
		"documento relacionado 1":       func(g *Guia) { g.Documentos = []Documento{{Tipo: "01"}} },
		"es la propia empresa":          func(g *Guia) { g.Motivo = "04" },
		"RUC y la razón social":         func(g *Guia) { g.Modalidad = Publico },
		"elija transporte privado":      func(g *Guia) { g.Modalidad, g.TransportistaRUC, g.TransportistaNombre = Publico, rucEmisor, "YO" },
		"modalidad del traslado":        func(g *Guia) { g.Modalidad = "03" },
		"DNI del destinatario":          func(g *Guia) { g.DestinatarioTipoDoc, g.DestinatarioDoc = "1", "123" },
		"código SUNAT de ambos":         func(g *Guia) { g.Motivo, g.DestinatarioDoc = "04", rucEmisor },
		"establecimiento del punto de ": func(g *Guia) { g.Partida.Establecimiento = "1" },
	}
	for want, cambio := range casos {
		g := valida()
		cambio(&g)
		err := Validar(&g, rucEmisor)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}

	// public transport and M1/L vehicles need no driver
	g = valida()
	g.Modalidad, g.TransportistaRUC, g.TransportistaNombre, g.Placa, g.Conductor = Publico, "20100070970", "TRANSPORTES S.A.", "", Conductor{}
	if err := Validar(&g, rucEmisor); err != nil {
		t.Error(err)
	}
	g = valida()
	g.VehiculoM1L, g.Placa, g.Conductor = true, "", Conductor{}
	if err := Validar(&g, rucEmisor); err != nil {
		t.Error(err)
	}
}
