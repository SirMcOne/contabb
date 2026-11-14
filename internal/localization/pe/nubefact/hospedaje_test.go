package nubefact

import (
	"strings"
	"testing"

	"contabb/internal/localization/pe/cpe"
)

// TestHospedajeNoDisponible checks that an exported lodging is not sent to
// NUBEFACT, whose fields for it are not confirmed.
func TestHospedajeNoDisponible(t *testing.T) {
	v := &cpe.Comprobante{Tipo: cpe.Boleta, Serie: "B001", Numero: 1, Moneda: "PEN", Operacion: cpe.OperacionHospedaje}
	if _, err := Documento(v); err == nil || !strings.Contains(err.Error(), "envío directo") {
		t.Errorf("exported lodging to NUBEFACT: %v", err)
	}
}
