package sunatapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// GRE sends guías de remisión with one token.
type GRE struct {
	c     *Cliente
	base  string
	token string
}

// GRE gets the token of the guías API: SUNAT's in production, the test
// server otherwise.
func (c *Cliente) GRE(ctx context.Context, cr Credenciales, beta bool) (*GRE, error) {
	base, dir := c.CPE, c.Seguridad+"/v1/clientessol/"+url.PathEscape(cr.ClientID)+"/oauth2/token/"
	if beta {
		base, dir = c.GREBeta, c.GREBeta+"/v1/clientessol/"+url.PathEscape(cr.ClientID)+"/oauth2/token"
	}
	t, err := c.tokenSOL(ctx, dir, "https://api-cpe.sunat.gob.pe", cr)
	if err != nil {
		return nil, err
	}
	return &GRE{c: c, base: base + "/v1/contribuyente/gem/comprobantes/", token: t}, nil
}

// Enviar sends the zip of a signed guía (nombre without extension) and
// returns the ticket SUNAT answers with.
func (g *GRE) Enviar(ctx context.Context, nombre string, zip []byte) (string, error) {
	suma := sha256.Sum256(zip)
	b, _ := json.Marshal(map[string]any{"archivo": map[string]string{
		"nomArchivo": nombre + ".zip",
		"arcGreZip":  base64.StdEncoding.EncodeToString(zip),
		"hashZip":    hex.EncodeToString(suma[:]),
	}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+url.PathEscape(nombre), strings.NewReader(string(b)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.token)
	var out struct {
		NumTicket string `json:"numTicket"`
	}
	if err := g.c.hacer(req, &out); err != nil {
		return "", err
	}
	if out.NumTicket == "" {
		return "", &Error{0, "no entregó el ticket de la guía"}
	}
	return out.NumTicket, nil
}

// States of a guía's ticket.
const (
	GREAceptado  = "0"
	GREEnProceso = "98"
	GREConError  = "99"
)

// EstadoGRE is the answer for a ticket: in process, accepted with its
// CDR, or with an error (and a CDR when SUNAT rejected the guía).
type EstadoGRE struct {
	Codigo        string
	CDR           []byte
	Error, Motivo string // numError, desError
}

// Consultar asks for the result of a ticket.
func (g *GRE) Consultar(ctx context.Context, ticket string) (EstadoGRE, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+"envios/"+url.PathEscape(ticket), nil)
	if err != nil {
		return EstadoGRE{}, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	var out struct {
		CodRespuesta   string `json:"codRespuesta"`
		ArcCdr         string `json:"arcCdr"`
		IndCdrGenerado string `json:"indCdrGenerado"`
		Error          struct {
			NumError string `json:"numError"`
			DesError string `json:"desError"`
		} `json:"error"`
	}
	if err := g.c.hacer(req, &out); err != nil {
		return EstadoGRE{}, err
	}
	e := EstadoGRE{Codigo: strings.TrimSpace(out.CodRespuesta), Error: strings.TrimSpace(out.Error.NumError),
		Motivo: strings.TrimSpace(out.Error.DesError)}
	if e.Codigo == "" {
		return e, &Error{0, "respuesta del ticket " + ticket + " sin estado"} // never assume one
	}
	if a := strings.TrimSpace(out.ArcCdr); a != "" {
		if e.CDR, err = base64.StdEncoding.DecodeString(a); err != nil {
			return e, &Error{0, "CDR ilegible en el ticket " + ticket}
		}
	}
	return e, nil
}
