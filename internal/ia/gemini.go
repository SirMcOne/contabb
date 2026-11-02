// Package ia answers questions in natural language: Gemini writes a
// PostgreSQL query from the question, contabb runs it read-only under
// row-level security, and (Enterprise plan) Gemini summarises the result.
package ia

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Modelo generates text from a prompt.
type Modelo interface {
	Generar(ctx context.Context, sistema, prompt string, json bool) (string, error)
}

// Config chooses how to reach Gemini:
//   - Vertex AI / Agent Platform (Proyecto set): credentials from a
//     service-account JSON (Credenciales) or the VM's own account;
//   - Gemini API (ClaveAPI set).
type Config struct {
	Proyecto     string // GCP project
	Region       string // "global" (default) or a region such as us-central1
	Modelo       string // default gemini-3-flash-preview
	Credenciales string // path to a service-account key (optional)
	ClaveAPI     string // Gemini API key (alternative to Vertex)
}

func (c Config) Activa() bool { return c.Proyecto != "" || c.ClaveAPI != "" }

type gemini struct {
	cfg   Config
	http  *http.Client
	token tokenSource
}

// NuevoGemini builds the client for the configured access.
func NuevoGemini(cfg Config) (Modelo, error) {
	if cfg.Modelo == "" {
		cfg.Modelo = "gemini-3-flash-preview"
	}
	if cfg.Region == "" {
		cfg.Region = "global" // the newest models are published in the global location first
	}
	g := &gemini{cfg: cfg, http: &http.Client{Timeout: 90 * time.Second}}
	switch {
	case cfg.ClaveAPI != "":
	case cfg.Credenciales != "":
		ts, err := cuentaServicio(cfg.Credenciales, g.http)
		if err != nil {
			return nil, err
		}
		g.token = ts
	case cfg.Proyecto != "":
		g.token = &metadatos{http: g.http}
	default:
		return nil, errors.New("IA sin configurar")
	}
	return g, nil
}

func (g *gemini) Generar(ctx context.Context, sistema, prompt string, comoJSON bool) (string, error) {
	body := map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": sistema}}},
		"contents":          []map[string]any{{"role": "user", "parts": []map[string]string{{"text": prompt}}}},
		"generationConfig":  map[string]any{"temperature": 0.1},
	}
	if comoJSON {
		body["generationConfig"].(map[string]any)["responseMimeType"] = "application/json"
	}
	data, _ := json.Marshal(body)
	var endpoint string
	if g.cfg.ClaveAPI != "" {
		endpoint = "https://generativelanguage.googleapis.com/v1beta/models/" + g.cfg.Modelo + ":generateContent?key=" + url.QueryEscape(g.cfg.ClaveAPI)
	} else {
		host := g.cfg.Region + "-aiplatform.googleapis.com"
		if g.cfg.Region == "global" {
			host = "aiplatform.googleapis.com"
		}
		endpoint = fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/publishers/google/models/%s:generateContent",
			host, g.cfg.Proyecto, g.cfg.Region, g.cfg.Modelo)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if g.token != nil {
		t, err := g.token.Token(ctx)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+t)
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("no se pudo conectar con Gemini: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		json.Unmarshal(raw, &e)
		return "", fmt.Errorf("Gemini respondió %d: %s", resp.StatusCode, strings.TrimSpace(e.Error.Message))
	}
	var r struct {
		Candidates []struct {
			Content struct {
				Parts []struct{ Text string } `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || len(r.Candidates) == 0 {
		return "", errors.New("Gemini no devolvió respuesta")
	}
	var out strings.Builder
	for _, p := range r.Candidates[0].Content.Parts {
		out.WriteString(p.Text)
	}
	return out.String(), nil
}

// ---- credentials ----

type tokenSource interface {
	Token(ctx context.Context) (string, error)
}

// metadatos reads the VM service account's token (needs the
// cloud-platform scope and the Vertex AI User role).
type metadatos struct {
	http  *http.Client
	mu    sync.Mutex
	tok   string
	vence time.Time
}

func (m *metadatos) Token(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tok != "" && time.Now().Before(m.vence) {
		return m.tok, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token", nil)
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := m.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("sin credenciales de la VM para Gemini: %w", err)
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&t) != nil || t.AccessToken == "" {
		return "", fmt.Errorf("la VM no entregó un token para Gemini (%d)", resp.StatusCode)
	}
	m.tok, m.vence = t.AccessToken, time.Now().Add(time.Duration(t.ExpiresIn-60)*time.Second)
	return m.tok, nil
}

// cuenta exchanges a signed JWT for a token (service-account key file).
type cuenta struct {
	email, tokenURI string
	key             *rsa.PrivateKey
	http            *http.Client
	mu              sync.Mutex
	tok             string
	vence           time.Time
}

func cuentaServicio(path string, h *http.Client) (*cuenta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("credenciales de Gemini: %w", err)
	}
	var k struct {
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
		TokenURI   string `json:"token_uri"`
	}
	if err := json.Unmarshal(raw, &k); err != nil || k.Email == "" {
		return nil, errors.New("el archivo de credenciales de Gemini no es una clave de cuenta de servicio")
	}
	block, _ := pem.Decode([]byte(k.PrivateKey))
	if block == nil {
		return nil, errors.New("clave privada de la cuenta de servicio ilegible")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("la cuenta de servicio no tiene clave RSA")
	}
	if k.TokenURI == "" {
		k.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &cuenta{email: k.Email, tokenURI: k.TokenURI, key: key, http: h}, nil
}

func (c *cuenta) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tok != "" && time.Now().Before(c.vence) {
		return c.tok, nil
	}
	b64 := func(v []byte) string { return base64.RawURLEncoding.EncodeToString(v) }
	ahora := time.Now().Unix()
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": c.email, "scope": "https://www.googleapis.com/auth/cloud-platform",
		"aud": c.tokenURI, "iat": ahora, "exp": ahora + 3600})
	firma := b64(head) + "." + b64(claims)
	h := sha256.Sum256([]byte(firma))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {firma + "." + b64(sig)}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURI, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&t) != nil || t.AccessToken == "" {
		return "", fmt.Errorf("Google rechazó la cuenta de servicio de Gemini (%d)", resp.StatusCode)
	}
	c.tok, c.vence = t.AccessToken, time.Now().Add(time.Duration(t.ExpiresIn-60)*time.Second)
	return c.tok, nil
}
