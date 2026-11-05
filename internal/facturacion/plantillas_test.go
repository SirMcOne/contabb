package facturacion

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
)

func TestCopiarYPlantillas(t *testing.T) {
	s, _, ctx, emp := setup(t)
	if err := s.GuardarSerie(ctx, emp, Serie{Serie: "F001", Tipo: cpe.Factura, Activo: true}); err != nil {
		t.Fatal(err)
	}
	v := factura()
	v.FechaVencimiento, v.Observaciones = "2026-11-28", "SERVICIO MENSUAL"
	v.Cuotas = []cpe.Cuota{{Fecha: "2026-11-28", Importe: "1218.00"}}
	v.Guias = []cpe.Guia{{Tipo: 1, SerieNumero: "T001-5"}}
	id, err := s.Guardar(ctx, emp, 0, 0, v)
	if err != nil {
		t.Fatal(err)
	}

	// copy: same data, new draft dated today, without the original sale's due date, instalments or guides
	cid, err := s.Copiar(ctx, emp, 0, id, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Documento(ctx, emp, cid)
	if err != nil {
		t.Fatal(err)
	}
	if cid == id || c.Estado != Borrador || c.Datos.Numero != 0 || c.Datos.FechaEmision != "2026-11-05" || c.Datos.FechaVencimiento != "" ||
		c.Datos.Cuotas != nil || c.Datos.Guias != nil || c.Datos.ClienteDoc != v.ClienteDoc || len(c.Datos.Items) != 2 ||
		c.Datos.Observaciones != "SERVICIO MENSUAL" || c.Datos.Totales.Total == "" {
		t.Fatalf("copy %+v", c.Datos)
	}

	// templates
	if _, err := s.GuardarPlantilla(ctx, emp, Plantilla{Nombre: "VACIA"}); err == nil {
		t.Error("template without items accepted")
	}
	if _, err := s.GuardarPlantilla(ctx, emp, Plantilla{Nombre: "MALA", Items: []cpe.Item{{Descripcion: "X", Cantidad: "uno", ValorUnitario: "1", TipoIGV: 1}}}); err == nil {
		t.Error("template with a bad quantity accepted")
	}
	pid, err := s.PlantillaDeCPE(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Plantilla(ctx, emp, pid)
	if err != nil {
		t.Fatal(err)
	}
	if p.Nombre != "INMUEBLES SAN DIEGO S A" || p.Observaciones != "SERVICIO MENSUAL" || len(p.Items) != 2 || p.Items[0].Descripcion != "SERVICIO" ||
		p.Items[0].Total != "" {
		t.Fatalf("template from voucher %+v", p)
	}
	// a second one from the same draft gets another name
	pid2, err := s.PlantillaDeCPE(ctx, emp, id)
	if err != nil {
		t.Fatal(err)
	}
	if p2, _ := s.Plantilla(ctx, emp, pid2); p2.Nombre != "INMUEBLES SAN DIEGO S A (2)" {
		t.Errorf("second template named %q", p2.Nombre)
	}
	p.Nombre = "INMUEBLES SAN DIEGO S A (2)"
	if _, err := s.GuardarPlantilla(ctx, emp, p); err == nil || !strings.Contains(err.Error(), "ya hay una plantilla") {
		t.Errorf("duplicate name: %v", err)
	}
	p.Nombre, p.Items = "ALQUILER", p.Items[:1]
	if _, err := s.GuardarPlantilla(ctx, emp, p); err != nil {
		t.Fatal(err)
	}
	list, err := s.Plantillas(ctx, emp)
	if err != nil || len(list) != 2 || list[0].Nombre != "ALQUILER" || len(list[0].Items) != 1 {
		t.Fatalf("list %+v %v", list, err)
	}
	if err := s.EliminarPlantilla(ctx, emp, pid2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plantilla(ctx, emp, pid2); err == nil {
		t.Error("deleted template still readable")
	}
}
