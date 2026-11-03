// Package facturacion issues electronic vouchers (Peru): configuration by
// company, series, product catalogue, drafts, sending through the
// company's channel (OSE NUBEFACT or SUNAT) and the provision entry.
package facturacion

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/contab"
	"contabb/internal/correo"
	"contabb/internal/localization/pe/cpe"
	"contabb/internal/localization/pe/gre"
	"contabb/internal/localization/pe/see"
	"contabb/internal/localization/pe/sunatapi"
	"contabb/internal/secreto"
)

type Service struct {
	pool   *pgxpool.Pool
	contab *contab.Service
	caja   *secreto.Caja
	// canal builds the sending channel of a company; tests replace it.
	canal func(Config) (Canal, error)
	// canalGuias builds the channel of the guías de remisión; tests replace it.
	canalGuias func(context.Context, Config) (CanalGuias, error)
	// api reaches SUNAT's REST APIs (SIRE, validity of vouchers).
	api *sunatapi.Cliente
	// enviar delivers mail; tests replace it.
	enviar func(context.Context, correo.Config, correo.Mensaje) error

	// CorreoGlobal is the server's mail account, used by companies without
	// their own.
	CorreoGlobal correo.Config
	// Representar renders the printed representation of a voucher as a
	// standalone HTML page, attached to the mail (set by the web server).
	Representar func(ctx context.Context, empresa int, id int64) ([]byte, error)
}

func New(pool *pgxpool.Pool, c *contab.Service, caja *secreto.Caja) *Service {
	s := &Service{pool: pool, contab: c, caja: caja, api: sunatapi.New(), enviar: correo.Enviar}
	s.canal, s.canalGuias = s.canalReal, s.canalGuiasReal
	return s
}

// Config is the invoicing setup of a company. Credentials are write-only:
// the Tiene* flags say whether one is stored, never its value.
type Config struct {
	EmpresaID      int
	Canal          string // "", nubefact, sunat
	Ambiente       string // beta, produccion
	NubefactRuta   string
	SolUsuario     string
	EnviarCliente  bool
	FormatoPDF     string
	Subdiario      string
	CtaCobrarMN    string
	CtaCobrarME    string
	CtaIGV         string
	CtaVentas      string
	CtaISC         string
	CtaICBPER      string
	CtaOtrosCargos string
	CtaAnticipos   string
	CtaPercepcion  string

	// issuer data for the XML sent directly to SUNAT
	NombreComercial, Ubigeo, Direccion, Urbanizacion   string
	Distrito, Provincia, Departamento, Establecimiento string
	CuentaDetracciones                                 string // Banco de la Nación

	// client of SUNAT's REST APIs (SIRE, validity of vouchers)
	APIClientID string
	// outgoing mail of the company (empty: the server's account)
	SMTPServidor, SMTPUsuario, SMTPRemitente string
	SMTPPuerto                               int

	TieneToken, TieneClaveSOL, TieneCertificado, TieneAPISecreto, TieneSMTPClave bool

	ruc, razonSocial                        string // of the company
	token                                   string // decrypted, only inside the package
	solClave, certificado, certificadoClave []byte // sealed
	apiSecreto, smtpClave                   []byte // sealed
}

// Credenciales are the secrets typed by the user; empty fields keep the
// stored value.
type Credenciales struct {
	NubefactToken    string
	ClaveSOL         string
	Certificado      []byte
	CertificadoClave string
	APISecreto       string
	SMTPClave        string
}

func (s *Service) Config(ctx context.Context, empresa int) (Config, error) {
	c := Config{EmpresaID: empresa, Ambiente: "beta", Establecimiento: "0000", SMTPPuerto: 587}
	if err := s.pool.QueryRow(ctx, `SELECT ruc, nombre FROM empresas WHERE id=$1`, empresa).Scan(&c.ruc, &c.razonSocial); err != nil {
		return c, err
	}
	var token []byte
	err := s.pool.QueryRow(ctx, `SELECT canal, ambiente, nubefact_ruta, nubefact_token, sol_usuario, sol_clave, certificado,
			certificado_clave, enviar_cliente, formato_pdf, subdiario, cta_cobrar_mn, cta_cobrar_me, cta_igv, cta_ventas,
			cta_isc, cta_icbper, cta_otros_cargos, cta_anticipos, cta_percepcion, nombre_comercial, ubigeo, direccion, urbanizacion,
			distrito, provincia, departamento, establecimiento, cuenta_detracciones, api_client_id, api_client_secret,
			smtp_servidor, smtp_puerto, smtp_usuario, smtp_clave, smtp_remitente
		FROM facturacion_config WHERE empresa_id=$1`, empresa).Scan(&c.Canal, &c.Ambiente, &c.NubefactRuta, &token, &c.SolUsuario,
		&c.solClave, &c.certificado, &c.certificadoClave, &c.EnviarCliente, &c.FormatoPDF, &c.Subdiario, &c.CtaCobrarMN, &c.CtaCobrarME,
		&c.CtaIGV, &c.CtaVentas, &c.CtaISC, &c.CtaICBPER, &c.CtaOtrosCargos, &c.CtaAnticipos, &c.CtaPercepcion, &c.NombreComercial,
		&c.Ubigeo, &c.Direccion, &c.Urbanizacion, &c.Distrito, &c.Provincia, &c.Departamento, &c.Establecimiento, &c.CuentaDetracciones,
		&c.APIClientID, &c.apiSecreto, &c.SMTPServidor, &c.SMTPPuerto, &c.SMTPUsuario, &c.smtpClave, &c.SMTPRemitente)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.TieneToken, c.TieneClaveSOL, c.TieneCertificado = token != nil, c.solClave != nil, c.certificado != nil
	c.TieneAPISecreto, c.TieneSMTPClave = c.apiSecreto != nil, c.smtpClave != nil
	if token != nil && s.caja != nil {
		if t, err := s.caja.Descifrar(token, contexto(empresa, "nubefact_token")); err == nil {
			c.token = string(t)
		}
	}
	return c, nil
}

// RUC and RazonSocial are the company's, for the printed voucher.
func (c Config) RUC() string         { return c.ruc }
func (c Config) RazonSocial() string { return c.razonSocial }

func contexto(empresa int, campo string) string { return fmt.Sprintf("empresa:%d:%s", empresa, campo) }

// GuardarConfig stores the setup; credentials are encrypted.
func (s *Service) GuardarConfig(ctx context.Context, c Config, cred Credenciales) error {
	var errs contab.ValidationError
	if c.Canal != "" && c.Canal != "nubefact" && c.Canal != "sunat" {
		errs = append(errs, "canal inválido")
	}
	if c.Ambiente != "produccion" {
		c.Ambiente = "beta"
	}
	c.NubefactRuta = strings.TrimSpace(c.NubefactRuta)
	if c.NubefactRuta != "" && !strings.HasPrefix(c.NubefactRuta, "https://") {
		errs = append(errs, "la ruta de NUBEFACT debe empezar con https://")
	}
	if c.Ubigeo != "" && (len(c.Ubigeo) != 6 || strings.Trim(c.Ubigeo, "0123456789") != "") {
		errs = append(errs, "el ubigeo tiene 6 dígitos")
	}
	if c.Establecimiento == "" {
		c.Establecimiento = "0000"
	}
	c.SMTPServidor, c.SMTPRemitente = strings.TrimSpace(c.SMTPServidor), strings.TrimSpace(c.SMTPRemitente)
	if c.SMTPPuerto == 0 {
		c.SMTPPuerto = 587
	}
	if c.SMTPPuerto < 1 || c.SMTPPuerto > 65535 {
		errs = append(errs, "puerto de correo inválido")
	}
	if c.SMTPServidor != "" || c.SMTPRemitente != "" {
		if _, err := correo.Direcciones(c.SMTPRemitente); err != nil || c.SMTPServidor == "" || strings.ContainsAny(c.SMTPRemitente, ",; ") {
			errs = append(errs, "para el correo indique el servidor SMTP y una sola dirección de remitente válida")
		}
	}
	if len(cred.Certificado) > 0 {
		if _, err := see.LeerPFX(cred.Certificado, cred.CertificadoClave); err != nil {
			errs = append(errs, err.Error())
		}
	}
	switch c.FormatoPDF {
	case "", "A4", "A5", "TICKET":
	default:
		errs = append(errs, "formato de PDF inválido")
	}
	for _, cta := range []string{c.CtaCobrarMN, c.CtaCobrarME, c.CtaIGV, c.CtaVentas, c.CtaISC, c.CtaICBPER, c.CtaOtrosCargos, c.CtaAnticipos, c.CtaPercepcion} {
		if cta == "" {
			continue
		}
		var imputable bool
		if err := s.pool.QueryRow(ctx, `SELECT imputable FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, c.EmpresaID, cta).Scan(&imputable); err != nil {
			errs = append(errs, "la cuenta "+cta+" no existe")
		} else if !imputable {
			errs = append(errs, "la cuenta "+cta+" no es imputable")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	seal := func(v []byte, campo string) ([]byte, error) {
		if len(v) == 0 {
			return nil, nil
		}
		return s.caja.Cifrar(v, contexto(c.EmpresaID, campo))
	}
	token, err := seal([]byte(strings.TrimSpace(cred.NubefactToken)), "nubefact_token")
	if err != nil {
		return err
	}
	clave, err := seal([]byte(cred.ClaveSOL), "sol_clave")
	if err != nil {
		return err
	}
	cert, err := seal(cred.Certificado, "certificado")
	if err != nil {
		return err
	}
	certClave, err := seal([]byte(cred.CertificadoClave), "certificado_clave")
	if err != nil {
		return err
	}
	apiSecreto, err := seal([]byte(strings.TrimSpace(cred.APISecreto)), "api_client_secret")
	if err != nil {
		return err
	}
	smtpClave, err := seal([]byte(cred.SMTPClave), "smtp_clave")
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO facturacion_config (empresa_id, canal, ambiente, nubefact_ruta, nubefact_token, sol_usuario,
			sol_clave, certificado, certificado_clave, enviar_cliente, formato_pdf, subdiario, cta_cobrar_mn, cta_cobrar_me, cta_igv,
			cta_ventas, cta_isc, cta_icbper, cta_otros_cargos, cta_anticipos, cta_percepcion, nombre_comercial, ubigeo, direccion,
			urbanizacion, distrito, provincia, departamento, establecimiento, cuenta_detracciones, api_client_id, api_client_secret,
			smtp_servidor, smtp_puerto, smtp_usuario, smtp_clave, smtp_remitente)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,
			$31,$32,$33,$34,$35,$36,$37)
		ON CONFLICT (empresa_id) DO UPDATE SET canal=EXCLUDED.canal, ambiente=EXCLUDED.ambiente, nubefact_ruta=EXCLUDED.nubefact_ruta,
			nubefact_token=COALESCE(EXCLUDED.nubefact_token, facturacion_config.nubefact_token), sol_usuario=EXCLUDED.sol_usuario,
			sol_clave=COALESCE(EXCLUDED.sol_clave, facturacion_config.sol_clave),
			certificado=COALESCE(EXCLUDED.certificado, facturacion_config.certificado),
			certificado_clave=COALESCE(EXCLUDED.certificado_clave, facturacion_config.certificado_clave),
			enviar_cliente=EXCLUDED.enviar_cliente, formato_pdf=EXCLUDED.formato_pdf, subdiario=EXCLUDED.subdiario,
			cta_cobrar_mn=EXCLUDED.cta_cobrar_mn, cta_cobrar_me=EXCLUDED.cta_cobrar_me, cta_igv=EXCLUDED.cta_igv,
			cta_ventas=EXCLUDED.cta_ventas, cta_isc=EXCLUDED.cta_isc, cta_icbper=EXCLUDED.cta_icbper,
			cta_otros_cargos=EXCLUDED.cta_otros_cargos, cta_anticipos=EXCLUDED.cta_anticipos, cta_percepcion=EXCLUDED.cta_percepcion,
			nombre_comercial=EXCLUDED.nombre_comercial, ubigeo=EXCLUDED.ubigeo, direccion=EXCLUDED.direccion,
			urbanizacion=EXCLUDED.urbanizacion, distrito=EXCLUDED.distrito, provincia=EXCLUDED.provincia,
			departamento=EXCLUDED.departamento, establecimiento=EXCLUDED.establecimiento, cuenta_detracciones=EXCLUDED.cuenta_detracciones,
			api_client_id=EXCLUDED.api_client_id,
			api_client_secret=COALESCE(EXCLUDED.api_client_secret, facturacion_config.api_client_secret),
			smtp_servidor=EXCLUDED.smtp_servidor, smtp_puerto=EXCLUDED.smtp_puerto, smtp_usuario=EXCLUDED.smtp_usuario,
			smtp_clave=COALESCE(EXCLUDED.smtp_clave, facturacion_config.smtp_clave), smtp_remitente=EXCLUDED.smtp_remitente`,
		c.EmpresaID, c.Canal, c.Ambiente, c.NubefactRuta, token, strings.TrimSpace(c.SolUsuario), clave, cert, certClave,
		c.EnviarCliente, c.FormatoPDF, c.Subdiario, c.CtaCobrarMN, c.CtaCobrarME, c.CtaIGV, c.CtaVentas, c.CtaISC, c.CtaICBPER,
		c.CtaOtrosCargos, c.CtaAnticipos, c.CtaPercepcion, strings.TrimSpace(c.NombreComercial), c.Ubigeo,
		strings.ToUpper(strings.TrimSpace(c.Direccion)), strings.ToUpper(strings.TrimSpace(c.Urbanizacion)),
		strings.ToUpper(strings.TrimSpace(c.Distrito)), strings.ToUpper(strings.TrimSpace(c.Provincia)),
		strings.ToUpper(strings.TrimSpace(c.Departamento)), c.Establecimiento, strings.TrimSpace(c.CuentaDetracciones),
		strings.TrimSpace(c.APIClientID), apiSecreto, c.SMTPServidor, c.SMTPPuerto, strings.TrimSpace(c.SMTPUsuario), smtpClave,
		c.SMTPRemitente)
	return err
}

// ---- series ----

// TiposSerie are the documents numbered with series: the vouchers and the
// guía de remisión remitente.
var TiposSerie = func() map[string]string {
	m := map[string]string{gre.Remitente: "Guía de remisión remitente"}
	for k, v := range cpe.NombreTipo {
		m[k] = v
	}
	return m
}()

type Serie struct {
	Serie, Tipo string
	Ultimo      int
	Activo      bool
}

func (s *Service) Series(ctx context.Context, empresa int) ([]Serie, error) {
	rows, err := s.pool.Query(ctx, `SELECT serie, tipo, ultimo, activo FROM series WHERE empresa_id=$1 ORDER BY tipo, serie`, empresa)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Serie, error) {
		var x Serie
		return x, r.Scan(&x.Serie, &x.Tipo, &x.Ultimo, &x.Activo)
	})
}

// GuardarSerie adds a series or changes its state; the last number can
// only grow, so already issued numbers are never reused.
func (s *Service) GuardarSerie(ctx context.Context, empresa int, x Serie) error {
	x.Serie = strings.ToUpper(strings.TrimSpace(x.Serie))
	if _, ok := TiposSerie[x.Tipo]; !ok || len(x.Serie) != 4 {
		return contab.ValidationError{"indique el tipo y una serie de 4 caracteres"}
	}
	pref := x.Serie[:1]
	if x.Tipo == gre.Remitente {
		if pref != "T" {
			return contab.ValidationError{"la serie de las guías de remisión remitente empieza con T"}
		}
	} else {
		contingencia := pref >= "0" && pref <= "9"
		ok := contingencia || (x.Tipo == cpe.Factura && pref == "F") || (x.Tipo == cpe.Boleta && pref == "B") ||
			((x.Tipo == cpe.NotaCredito || x.Tipo == cpe.NotaDebito) && (pref == "F" || pref == "B"))
		if !ok {
			return contab.ValidationError{"la serie de facturas y sus notas empieza con F; la de boletas y sus notas, con B (contingencia: con un dígito)"}
		}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO series (empresa_id, serie, tipo, ultimo, activo) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (empresa_id, serie, tipo) DO UPDATE SET activo=EXCLUDED.activo, ultimo=GREATEST(series.ultimo, EXCLUDED.ultimo)`,
		empresa, x.Serie, x.Tipo, x.Ultimo, x.Activo)
	return err
}

// ---- productos ----

type Producto struct {
	Codigo, Descripcion, Unidad, CodigoSunat string
	ValorUnitario                            string // sin IGV
	Moneda                                   string
	TipoIGV                                  int
	CuentaVentas                             string
	Activo                                   bool
}

func (s *Service) Productos(ctx context.Context, empresa int, q string, soloActivos bool) ([]Producto, error) {
	rows, err := s.pool.Query(ctx, `SELECT codigo, descripcion, unidad, codigo_sunat, trim_scale(valor_unitario)::text, moneda, tipo_igv,
			cuenta_ventas, activo
		FROM productos WHERE empresa_id=$1 AND ($2 = '' OR codigo LIKE $2 || '%' OR upper(descripcion) LIKE '%' || $2 || '%')
			AND (NOT $3 OR activo)
		ORDER BY codigo LIMIT 500`, empresa, strings.ToUpper(strings.TrimSpace(q)), soloActivos)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Producto, error) {
		var p Producto
		return p, r.Scan(&p.Codigo, &p.Descripcion, &p.Unidad, &p.CodigoSunat, &p.ValorUnitario, &p.Moneda, &p.TipoIGV, &p.CuentaVentas, &p.Activo)
	})
}

func (s *Service) GuardarProducto(ctx context.Context, empresa int, p Producto) error {
	p.Codigo = strings.ToUpper(strings.TrimSpace(p.Codigo))
	p.Descripcion = strings.TrimSpace(p.Descripcion)
	var errs contab.ValidationError
	if p.Codigo == "" || p.Descripcion == "" {
		errs = append(errs, "código y descripción son obligatorios")
	}
	prueba := cpe.Comprobante{Items: []cpe.Item{{Descripcion: "x", Cantidad: "1", ValorUnitario: p.ValorUnitario, TipoIGV: p.TipoIGV}}}
	if err := cpe.Calcular(&prueba); err != nil {
		errs = append(errs, "valor unitario o tipo de IGV inválido")
	}
	if p.Unidad == "" {
		p.Unidad = "NIU"
	}
	if p.Moneda == "" {
		p.Moneda = "PEN"
	}
	if p.CuentaVentas != "" {
		var ok bool
		s.pool.QueryRow(ctx, `SELECT imputable FROM cuentas WHERE empresa_id=$1 AND codigo=$2`, empresa, p.CuentaVentas).Scan(&ok)
		if !ok {
			errs = append(errs, "la cuenta de ventas no existe o no es imputable")
		}
	}
	if len(errs) > 0 {
		return errs
	}
	if p.ValorUnitario == "" {
		p.ValorUnitario = "0"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO productos (empresa_id, codigo, descripcion, unidad, codigo_sunat, valor_unitario, moneda, tipo_igv,
			cuenta_ventas, activo) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (empresa_id, codigo) DO UPDATE SET descripcion=EXCLUDED.descripcion, unidad=EXCLUDED.unidad,
			codigo_sunat=EXCLUDED.codigo_sunat, valor_unitario=EXCLUDED.valor_unitario, moneda=EXCLUDED.moneda,
			tipo_igv=EXCLUDED.tipo_igv, cuenta_ventas=EXCLUDED.cuenta_ventas, activo=EXCLUDED.activo`,
		empresa, p.Codigo, p.Descripcion, strings.ToUpper(p.Unidad), p.CodigoSunat, p.ValorUnitario, p.Moneda, p.TipoIGV, p.CuentaVentas, p.Activo)
	return err
}
