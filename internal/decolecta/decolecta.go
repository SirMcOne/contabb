// Package decolecta queries the Decolecta API (api.decolecta.com): SUNAT
// exchange rates, taxpayers by RUC and people by DNI (RENIEC).
package decolecta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"contabb/internal/money"
)

// ErrNoEncontrado means the document does not exist or is not valid.
var ErrNoEncontrado = errors.New("documento no encontrado")

type Client struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

func New(token string) *Client {
	return &Client{Token: token, BaseURL: "https://api.decolecta.com/v1", HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// TipoCambio is the SUNAT dollar rate of a day.
type TipoCambio struct {
	Fecha         time.Time
	Compra, Venta money.Rate
}

type tcJSON struct {
	Buy  string `json:"buy_price"`
	Sell string `json:"sell_price"`
	Date string `json:"date"`
}

func (t tcJSON) parse() (TipoCambio, error) {
	f, err := time.Parse("2006-01-02", t.Date)
	if err != nil {
		return TipoCambio{}, fmt.Errorf("fecha inválida %q", t.Date)
	}
	c, err1 := money.ParseRate(t.Buy)
	v, err2 := money.ParseRate(t.Sell)
	if err1 != nil || err2 != nil || c <= 0 || v <= 0 {
		return TipoCambio{}, fmt.Errorf("tipo de cambio inválido del %s", t.Date)
	}
	return TipoCambio{Fecha: f, Compra: c, Venta: v}, nil
}

// TipoCambioDia returns the SUNAT rate published for fecha.
func (c *Client) TipoCambioDia(ctx context.Context, fecha time.Time) (time.Time, money.Rate, money.Rate, error) {
	var t tcJSON
	if err := c.get(ctx, "/tipo-cambio/sunat", url.Values{"date": {fecha.Format("2006-01-02")}}, &t); err != nil {
		return time.Time{}, 0, 0, err
	}
	tc, err := t.parse()
	return tc.Fecha, tc.Compra, tc.Venta, err
}

// TipoCambioMes returns every SUNAT rate published in a month.
func (c *Client) TipoCambioMes(ctx context.Context, anio, mes int) ([]TipoCambio, error) {
	var list []tcJSON
	if err := c.get(ctx, "/tipo-cambio/sunat", url.Values{"year": {strconv.Itoa(anio)}, "month": {strconv.Itoa(mes)}}, &list); err != nil {
		return nil, err
	}
	out := make([]TipoCambio, 0, len(list))
	for _, t := range list {
		tc, err := t.parse()
		if err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, nil
}

// Persona is a taxpayer (RUC) or a person (DNI).
type Persona struct {
	Documento string `json:"documento"`
	Nombre    string `json:"nombre"`
	Direccion string `json:"direccion,omitempty"`
	Ubigeo    string `json:"ubigeo,omitempty"`    // RUC: district code
	Estado    string `json:"estado,omitempty"`    // RUC: ACTIVO, BAJA…
	Condicion string `json:"condicion,omitempty"` // RUC: HABIDO, NO HABIDO…
	// DNI: the name in parts, for forms that keep them apart
	Nombres   string `json:"nombres,omitempty"`
	ApPaterno string `json:"ap_paterno,omitempty"`
	ApMaterno string `json:"ap_materno,omitempty"`
}

// RUC looks up a taxpayer in SUNAT.
func (c *Client) RUC(ctx context.Context, numero string) (Persona, error) {
	var r struct {
		RazonSocial string `json:"razon_social"`
		Numero      string `json:"numero_documento"`
		Estado      string `json:"estado"`
		Condicion   string `json:"condicion"`
		Direccion   string `json:"direccion"`
		Distrito    string `json:"distrito"`
		Provincia   string `json:"provincia"`
		Depto       string `json:"departamento"`
		Ubigeo      string `json:"ubigeo"`
	}
	if err := c.get(ctx, "/sunat/ruc", url.Values{"numero": {numero}}, &r); err != nil {
		return Persona{}, err
	}
	dir := strings.TrimSpace(r.Direccion)
	for _, p := range []string{r.Distrito, r.Provincia, r.Depto} {
		if p = strings.TrimSpace(p); p != "" && p != "-" {
			dir += " - " + p
		}
	}
	return Persona{Documento: r.Numero, Nombre: strings.TrimSpace(r.RazonSocial), Direccion: dir, Ubigeo: strings.TrimSpace(r.Ubigeo), Estado: r.Estado, Condicion: r.Condicion}, nil
}

// DNI looks up a person in RENIEC; the name is "APELLIDOS NOMBRES".
func (c *Client) DNI(ctx context.Context, numero string) (Persona, error) {
	var r struct {
		Nombres  string `json:"first_name"`
		Paterno  string `json:"first_last_name"`
		Materno  string `json:"second_last_name"`
		Numero   string `json:"document_number"`
		FullName string `json:"full_name"`
	}
	if err := c.get(ctx, "/reniec/dni", url.Values{"numero": {numero}}, &r); err != nil {
		return Persona{}, err
	}
	nombre := strings.Join(strings.Fields(r.Paterno+" "+r.Materno+" "+r.Nombres), " ")
	if nombre == "" {
		nombre = strings.TrimSpace(r.FullName)
	}
	return Persona{Documento: r.Numero, Nombre: nombre, Nombres: strings.TrimSpace(r.Nombres), ApPaterno: strings.TrimSpace(r.Paterno),
		ApMaterno: strings.TrimSpace(r.Materno)}, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("decolecta: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity:
		return ErrNoEncontrado
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("decolecta: token inválido o sin permiso")
	case resp.StatusCode == http.StatusTooManyRequests:
		return errors.New("decolecta: se superó el límite de consultas")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("decolecta: respuesta %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decolecta: respuesta inválida: %w", err)
	}
	return nil
}
