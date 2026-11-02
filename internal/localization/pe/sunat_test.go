package pe

import "testing"

func TestValidRUC(t *testing.T) {
	for ruc, want := range map[string]bool{"20101710913": true, "20331898008": true, "20101710914": false, "2010171091": false, "ABCDEFGHIJK": false} {
		if got := ValidRUC(ruc); got != want {
			t.Errorf("ValidRUC(%s) = %v", ruc, got)
		}
	}
}

func TestTipoComprobante(t *testing.T) {
	if got := TipoComprobante("01"); got != "01" {
		t.Errorf("stored code: %s", got)
	}
	if got := TipoComprobante(""); got != "00" {
		t.Errorf("no code: %s", got)
	}
	if got := TipoComprobante("FT"); got != "00" {
		t.Errorf("not a code: %s", got)
	}
	if DocIdentidadTipo("40987858") != "1" || DocIdentidadTipo("20101710913") != "6" || DocIdentidadTipo("0000") != "0" {
		t.Error("DocIdentidadTipo")
	}
}
