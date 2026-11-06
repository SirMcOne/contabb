package plataforma

import "testing"

func TestNormalizar(t *testing.T) {
	c := Contacto{Nombre: "  Ana   Pérez ", Correo: " ana@empresa.pe ", Pais: "PE", Telefono: "987-654 321", Mensaje: " Hola "}
	if err := c.Normalizar(); err != nil {
		t.Fatal(err)
	}
	if c.Nombre != "Ana Pérez" || c.Correo != "ana@empresa.pe" || c.Telefono != "+51 987654321" || c.Mensaje != "Hola" {
		t.Errorf("%+v", c)
	}
	// saving normalizes again: the prefix is kept, not rejected
	if err := c.Normalizar(); err != nil || c.Telefono != "+51 987654321" {
		t.Errorf("twice: %q %v", c.Telefono, err)
	}
	// no phone: no country
	sin := Contacto{Nombre: "Ana", Correo: "ana@empresa.pe", Pais: "PE"}
	if err := sin.Normalizar(); err != nil || sin.Pais != "" {
		t.Errorf("without phone: %+v %v", sin, err)
	}
	malos := []Contacto{
		{Nombre: "", Correo: "ana@empresa.pe"},
		{Nombre: "Ana", Correo: "ana"},
		{Nombre: "Ana", Correo: "Ana <ana@empresa.pe>"},
		{Nombre: "Ana", Correo: "ana@localhost"},
		{Nombre: "Ana", Correo: "ana@empresa.pe", Pais: "XX", Telefono: "987654321"},
		{Nombre: "Ana", Correo: "ana@empresa.pe", Pais: "PE", Telefono: "98765abc"},
		{Nombre: "Ana", Correo: "ana@empresa.pe", Pais: "PE", Telefono: "123"},
	}
	for _, m := range malos {
		if err := m.Normalizar(); err == nil {
			t.Errorf("accepted %+v", m)
		}
	}
}
