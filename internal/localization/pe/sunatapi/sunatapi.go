// Package sunatapi talks to SUNAT's REST APIs with the API credentials a
// taxpayer generates in SUNAT Operaciones en Línea: the validity query of
// vouchers (Consulta Integrada de Comprobantes de Pago), the download of
// the SIRE proposals (RVIE sales, RCE purchases) and the sending of
// guías de remisión electrónicas.
package sunatapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Credenciales are the API client of the taxpayer plus, for the SIRE, its
// secondary SOL user.
type Credenciales struct {
	ClientID, ClientSecret string
	RUC, Usuario, Clave    string // SOL: needed by the SIRE only
}

// Cliente holds the base URLs (tests point them at a local server).
type Cliente struct {
	HTTP      *http.Client
	Seguridad string // OAuth tokens
	API       string // validity of vouchers
	SIRE      string
	CPE       string // guías de remisión
	// GREBeta is the test server for guías (SUNAT has no beta of its own;
	// NUBEFACT offers one with the same API), for tokens and sending.
	GREBeta string
	// Espera is the pause between checks of a SIRE ticket; Intentos bounds them.
	Espera   time.Duration
	Intentos int
}

func New() *Cliente {
	return &Cliente{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		Seguridad: "https://api-seguridad.sunat.gob.pe",
		API:       "https://api.sunat.gob.pe",
		SIRE:      "https://api-sire.sunat.gob.pe",
		CPE:       "https://api-cpe.sunat.gob.pe",
		GREBeta:   "https://gre-test.nubefact.com",
		Espera:    2 * time.Second,
		Intentos:  15,
	}
}

// Error is an answer of SUNAT that is not a success.
type Error struct {
	Estado  int
	Mensaje string
}

func (e *Error) Error() string {
	if e.Estado == 0 {
		return "SUNAT: " + e.Mensaje
	}
	return fmt.Sprintf("SUNAT respondió %d: %s", e.Estado, e.Mensaje)
}

func (c *Cliente) token(ctx context.Context, dir string, form url.Values) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dir, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := c.hacer(req, &out); err != nil {
		var e *Error
		if errors.As(err, &e) && (e.Estado == 400 || e.Estado == 401) {
			return "", &Error{e.Estado, "credenciales de la API de SUNAT rechazadas: " + e.Mensaje}
		}
		return "", err
	}
	if out.AccessToken == "" {
		return "", &Error{0, strings.TrimSpace("no entregó el token " + out.ErrorDescription)}
	}
	return out.AccessToken, nil
}

// tokenAPI is the client-credentials token of the validity query.
func (c *Cliente) tokenAPI(ctx context.Context, cr Credenciales) (string, error) {
	if cr.ClientID == "" || cr.ClientSecret == "" {
		return "", &Error{0, "falta el client ID o el client secret de la API de SUNAT en la configuración de facturación"}
	}
	return c.token(ctx, c.Seguridad+"/v1/clientesextranet/"+url.PathEscape(cr.ClientID)+"/oauth2/token/", url.Values{
		"grant_type":    {"client_credentials"},
		"scope":         {"https://api.sunat.gob.pe/v1/contribuyente/contribuyentes"},
		"client_id":     {cr.ClientID},
		"client_secret": {cr.ClientSecret},
	})
}

// tokenSIRE is the password token of the SIRE (RUC + secondary SOL user).
func (c *Cliente) tokenSIRE(ctx context.Context, cr Credenciales) (string, error) {
	return c.tokenSOL(ctx, c.Seguridad+"/v1/clientessol/"+url.PathEscape(cr.ClientID)+"/oauth2/token/", "https://api-sire.sunat.gob.pe", cr)
}

// tokenSOL is a password token: the API client plus RUC + secondary SOL user.
func (c *Cliente) tokenSOL(ctx context.Context, dir, scope string, cr Credenciales) (string, error) {
	if cr.ClientID == "" || cr.ClientSecret == "" {
		return "", &Error{0, "falta el client ID o el client secret de la API de SUNAT en la configuración de facturación"}
	}
	if cr.Usuario == "" || cr.Clave == "" {
		return "", &Error{0, "falta el usuario secundario SOL o su clave en la configuración de facturación"}
	}
	usuario := cr.Usuario
	if !strings.HasPrefix(usuario, cr.RUC) {
		usuario = cr.RUC + usuario
	}
	return c.token(ctx, dir, url.Values{
		"grant_type":    {"password"},
		"scope":         {scope},
		"client_id":     {cr.ClientID},
		"client_secret": {cr.ClientSecret},
		"username":      {usuario},
		"password":      {cr.Clave},
	})
}

// hacer runs a request and decodes a JSON answer into out (when not nil).
func (c *Cliente) hacer(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo conectar con SUNAT: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &Error{res.StatusCode, mensaje(body)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &Error{res.StatusCode, "respuesta inesperada: " + recortar(string(body))}
	}
	return nil
}

// mensaje extracts the explanation of an error answer, whatever its shape.
func mensaje(body []byte) string {
	var m struct {
		Msg              string `json:"msg"`
		Message          string `json:"message"`
		ErrorDescription string `json:"error_description"`
		Error            any    `json:"error"`
		Errors           []struct {
			Cod string `json:"cod"`
			Msg string `json:"msg"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &m) == nil {
		var detalle []string // the list explains more than the generic msg
		for _, e := range m.Errors {
			if e.Msg != "" {
				detalle = append(detalle, strings.TrimSpace(e.Cod+" "+e.Msg))
			}
		}
		if len(detalle) > 0 {
			return strings.Join(detalle, "; ")
		}
		for _, s := range []string{m.Msg, m.Message, m.ErrorDescription} {
			if s != "" {
				return s
			}
		}
		if len(m.Errors) > 0 && m.Errors[0].Msg != "" {
			return m.Errors[0].Msg
		}
		if s, ok := m.Error.(string); ok && s != "" {
			return s
		}
	}
	// SUNAT's gateway answers some errors with an HTML page: its title says it
	t := string(body)
	if i := strings.Index(t, "<title>"); i >= 0 {
		if j := strings.Index(t[i:], "</title>"); j > 0 {
			return strings.TrimSpace(t[i+7 : i+j])
		}
	}
	return recortar(t)
}

func recortar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	if s == "" {
		s = "sin detalle"
	}
	return s
}

// ---- validity of vouchers ----

// Consulta identifies a voucher to check. Tipo is SUNAT's table 10 code
// (01, 03, 07, 08, 04, R1…); Monto, the total in the voucher's currency, is
// optional.
type Consulta struct {
	RUCEmisor, Tipo, Serie, Numero string
	Fecha                          time.Time
	Monto                          string
}

// Validez is SUNAT's answer.
type Validez struct {
	Estado        string // 0 no existe, 1 aceptado, 2 anulado, 3 autorizado, 4 no autorizado
	EstadoRUC     string
	Domicilio     string
	Observaciones []string
}

var estadosCP = map[string]string{"0": "NO EXISTE", "1": "ACEPTADO", "2": "ANULADO", "3": "AUTORIZADO", "4": "NO AUTORIZADO"}

var estadosRUC = map[string]string{"00": "ACTIVO", "01": "BAJA PROVISIONAL", "02": "BAJA PROVISIONAL DE OFICIO",
	"03": "SUSPENSIÓN TEMPORAL", "10": "BAJA DEFINITIVA", "11": "BAJA DEFINITIVA DE OFICIO", "22": "INHABILITADO VENTA ÚNICA"}

var domicilios = map[string]string{"00": "HABIDO", "09": "PENDIENTE", "11": "POR VERIFICAR", "12": "NO HABIDO", "20": "NO HALLADO"}

// Valido tells a voucher SUNAT knows as accepted (electronic) or
// authorized (printed).
func (v Validez) Valido() bool { return v.Estado == "1" || v.Estado == "3" }

// Descripcion is the answer in words, for the user.
func (v Validez) Descripcion() string {
	partes := []string{nombre(estadosCP, v.Estado)}
	if v.EstadoRUC != "" {
		partes = append(partes, "RUC "+nombre(estadosRUC, v.EstadoRUC))
	}
	if v.Domicilio != "" {
		partes = append(partes, nombre(domicilios, v.Domicilio))
	}
	partes = append(partes, v.Observaciones...)
	return strings.Join(partes, " · ")
}

func nombre(m map[string]string, k string) string {
	if n, ok := m[k]; ok {
		return n
	}
	return "código " + k
}

// Validador checks vouchers with one token.
type Validador struct {
	c     *Cliente
	ruc   string
	token string
}

// Validador gets the token of the validity query for the taxpayer ruc.
func (c *Cliente) Validador(ctx context.Context, cr Credenciales) (*Validador, error) {
	t, err := c.tokenAPI(ctx, cr)
	if err != nil {
		return nil, err
	}
	return &Validador{c: c, ruc: cr.RUC, token: t}, nil
}

func (v *Validador) Validar(ctx context.Context, q Consulta) (Validez, error) {
	numero := strings.TrimLeft(strings.TrimSpace(q.Numero), "0")
	if _, err := strconv.Atoi(numero); err != nil {
		return Validez{}, &Error{0, "número de comprobante inválido: " + q.Numero}
	}
	cuerpo := map[string]string{
		"numRuc":       q.RUCEmisor,
		"codComp":      q.Tipo,
		"numeroSerie":  strings.ToUpper(strings.TrimSpace(q.Serie)),
		"numero":       numero,
		"fechaEmision": q.Fecha.Format("02/01/2006"),
	}
	if q.Monto != "" {
		cuerpo["monto"] = q.Monto
	}
	b, _ := json.Marshal(cuerpo)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		v.c.API+"/v1/contribuyente/contribuyentes/"+url.PathEscape(v.ruc)+"/validarcomprobante", strings.NewReader(string(b)))
	if err != nil {
		return Validez{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+v.token)
	var out struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			EstadoCp      string   `json:"estadoCp"`
			EstadoRuc     string   `json:"estadoRuc"`
			CondDomiRuc   string   `json:"condDomiRuc"`
			Observaciones []string `json:"observaciones"`
		} `json:"data"`
	}
	if err := v.c.hacer(req, &out); err != nil {
		return Validez{}, err
	}
	if !out.Success || out.Data.EstadoCp == "" {
		return Validez{}, &Error{0, recortar(out.Message)} // never assume a state
	}
	return Validez{Estado: out.Data.EstadoCp, EstadoRUC: out.Data.EstadoRuc, Domicilio: out.Data.CondDomiRuc,
		Observaciones: out.Data.Observaciones}, nil
}

// ---- SIRE ----

// Libro of the SIRE: the sales (RVIE) or purchases (RCE) proposal.
const (
	RVIE = "rvie"
	RCE  = "rce"
)

// TicketPendiente is the error of a SIRE proposal SUNAT has not finished
// preparing: the ticket can be checked again later instead of asking for
// a new one.
type TicketPendiente struct {
	Ticket string
	Estado string // SUNAT's description of the process, if it gave one
}

func (e *TicketPendiente) Error() string {
	m := "SUNAT aún prepara la propuesta (ticket " + e.Ticket
	if e.Estado != "" {
		m += ", estado: " + e.Estado
	}
	return m + "); vuelva a consultar en unos minutos"
}

// Propuesta downloads the SIRE proposal of a period (yyyymm) as SUNAT
// gives it (a .zip with the .txt). SUNAT prepares the file behind a
// ticket, which is checked until the file is ready; given a ticket from
// an earlier request, it checks that one instead of asking for a new one.
// A ticket still in process is a *TicketPendiente.
func (c *Cliente) Propuesta(ctx context.Context, cr Credenciales, libro, periodo, ticket string) ([]byte, error) {
	if len(periodo) != 6 {
		return nil, &Error{0, "periodo inválido " + periodo}
	}
	t, err := c.tokenSIRE(ctx, cr)
	if err != nil {
		return nil, err
	}
	base := c.SIRE + "/v1/contribuyente/migeigv/libros/"
	var pedir, codLibro string
	switch libro {
	case RVIE:
		pedir = base + "rvie/propuesta/web/propuesta/" + periodo + "/exportapropuesta?codTipoArchivo=0"
		codLibro = "140000"
	case RCE:
		pedir = base + "rce/propuesta/web/propuesta/" + periodo + "/exportacioncomprobantepropuesta?codTipoArchivo=0&codOrigenEnvio=2"
		codLibro = "080000"
	default:
		return nil, &Error{0, "libro SIRE inválido " + libro}
	}
	get := func(u string, out any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+t)
		return c.hacer(req, out)
	}
	reusado := ticket != ""
	if !reusado {
		var err error
		if ticket, err = pedirTicket(get, pedir, cr); err != nil {
			return nil, err
		}
	}
	type archivo struct {
		Nombre string `json:"nomArchivoReporte"`
		Tipo   string `json:"codTipoAchivoReporte"` // sic, as SUNAT names it
		Tipo2  string `json:"codTipoArchivoReporte"`
	}
	var listo *archivo
	var estadoSunat string
	visto := false
	for i := 0; i < c.Intentos && listo == nil; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(c.Espera):
			}
		}
		var estado struct {
			Registros []struct {
				NumTicket        string    `json:"numTicket"`
				CodEstadoProceso string    `json:"codEstadoProceso"`
				DesEstadoProceso string    `json:"desEstadoProceso"`
				ArchivoReporte   []archivo `json:"archivoReporte"`
			} `json:"registros"`
		}
		q := url.Values{"perIni": {periodo}, "perFin": {periodo}, "page": {"1"}, "perPage": {"20"}, "numTicket": {ticket}}
		if err := get(base+"rvierce/gestionprocesosmasivos/web/masivo/consultaestadotickets?"+q.Encode(), &estado); err != nil {
			return nil, err
		}
		for _, r := range estado.Registros {
			if r.NumTicket != "" && r.NumTicket != ticket {
				continue
			}
			visto, estadoSunat = true, r.DesEstadoProceso
			if len(r.ArchivoReporte) > 0 && r.ArchivoReporte[0].Nombre != "" {
				listo = &r.ArchivoReporte[0]
			} else if strings.Contains(strings.ToLower(r.DesEstadoProceso), "error") {
				return nil, &Error{0, "el ticket " + ticket + " terminó con error: " + r.DesEstadoProceso}
			}
		}
	}
	if listo == nil {
		if reusado && !visto {
			return nil, &Error{0, "SUNAT ya no muestra el ticket " + ticket + " del periodo " + periodo}
		}
		return nil, &TicketPendiente{Ticket: ticket, Estado: estadoSunat}
	}
	tipo := listo.Tipo
	if tipo == "" {
		tipo = listo.Tipo2
	}
	q := url.Values{"nomArchivoReporte": {listo.Nombre}, "codTipoArchivoReporte": {tipo}, "codLibro": {codLibro}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"rvierce/gestionprocesosmasivos/web/masivo/archivoreporte?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no se pudo conectar con SUNAT: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, &Error{res.StatusCode, mensaje(data)}
	}
	return data, nil
}

// pedirTicket asks SUNAT to prepare a SIRE proposal and returns its ticket.
func pedirTicket(get func(string, any) error, pedir string, cr Credenciales) (string, error) {
	var ticket struct {
		NumTicket string `json:"numTicket"`
	}
	if err := get(pedir, &ticket); err != nil {
		var e *Error
		if errors.As(err, &e) && e.Estado == http.StatusUnauthorized {
			// the token was issued, so the client and password are right:
			// the SOL user lacks access to the SIRE
			return "", &Error{e.Estado, "SUNAT aceptó las credenciales pero no autorizó el SIRE al usuario SOL " + strings.TrimPrefix(cr.Usuario, cr.RUC) +
				": en SUNAT Operaciones en Línea asígnele el perfil del SIRE (Gestión de usuarios secundarios) o use un usuario que lo tenga"}
		}
		return "", err
	}
	if ticket.NumTicket == "" {
		return "", &Error{0, "no entregó el ticket de la propuesta"}
	}
	return ticket.NumTicket, nil
}
