package contab

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	L "contabb/internal/localization"
)

// Names of the general tables (tablas_generales.tabla) the code relies on.
const (
	TablaIndice          = L.TablaIndice
	TablaSubdiarios      = L.TablaSubdiarios
	TablaMonedas         = L.TablaMonedas
	TablaCentrosCosto    = L.TablaCentrosCosto
	TablaTiposDocumento  = L.TablaTiposDocumento
	TablaTiposAnexo      = L.TablaTiposAnexo
	TablaTiposCuenta     = L.TablaTiposCuenta
	TablaNivelesSaldo    = L.TablaNivelesSaldo
	TablaTiposConversion = L.TablaTiposConversion
)

// Catalogo lists the tables above with their default description, for
// companies whose "tablas" index does not describe them.
var Catalogo = []struct{ Clave, Descripcion string }{
	{TablaSubdiarios, "SUBDIARIOS"},
	{TablaMonedas, "MONEDAS"},
	{TablaCentrosCosto, "CENTROS DE COSTO"},
	{TablaTiposDocumento, "TIPOS DE DOCUMENTO"},
	{TablaTiposAnexo, "TIPOS DE ANEXO"},
	{TablaTiposCuenta, "TIPOS DE CUENTA"},
	{TablaNivelesSaldo, "NIVELES DE SALDO"},
	{TablaTiposConversion, "TIPOS DE CONVERSIÓN DE MONEDA"},
}

// Exchange-rate conversion of a voucher (comprobantes.tipo_conversion).
const (
	ConvVenta    = L.ConvVenta
	ConvCompra   = L.ConvCompra
	ConvEspecial = L.ConvEspecial
	ConvFecha    = L.ConvFecha
)

// Origin of a register document (registros.origen).
const (
	OrigenAuto      = "auto"      // derived from the voucher lines
	OrigenManual    = "manual"    // edited by hand
	OrigenImportado = "importado" // migrated from another system
	OrigenCPE       = "cpe"       // amounts of the electronic voucher that generated it
)

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Pais returns the localization of a company.
func (s *Service) Pais(ctx context.Context, empresa int) (L.Pais, error) {
	return paisDe(ctx, s.pool, empresa)
}

func paisDe(ctx context.Context, q querier, empresa int) (L.Pais, error) {
	var codigo string
	if err := q.QueryRow(ctx, `SELECT pais FROM empresas WHERE id=$1`, empresa).Scan(&codigo); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ValidationError{"la empresa no existe"}
		}
		return nil, err
	}
	return L.Obtener(codigo)
}
