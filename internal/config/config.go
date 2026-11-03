// Package config reads settings from the environment, loading a local .env
// file first when present. Real environment variables take precedence.
package config

import (
	"bufio"
	"errors"
	"os"
	"strings"
)

type Config struct {
	DatabaseURL string // owner role: migrations and admin commands
	// AppDatabaseURL connects the web server as db.AppRole, so row-level
	// security applies; required unless CONTABB_SIN_RLS=1 (development only).
	AppDatabaseURL string
	SinRLS         bool
	Dominio        string // main domain, for licence subdomains
	Addr           string
	HTTPS          bool   // the site is served over HTTPS (CONTABB_HTTPS=1)
	Decolecta      string // API token for RUC/DNI lookups and SUNAT rates
	// ClaveMaestra (base64 of 32 bytes) encrypts invoicing credentials.
	ClaveMaestra string
	// Gemini through Agent Platform (Vertex AI) or the Gemini API
	IAProyecto, IARegion, IAModelo, IACredenciales, IAClave string
	// SMTP account that mails vouchers for companies without their own
	SMTPServidor, SMTPPuerto, SMTPUsuario, SMTPClave, SMTPRemitente string
}

func Load() (Config, error) {
	loadDotEnv(".env")
	c := Config{
		DatabaseURL:    os.Getenv("CONTABB_DATABASE_URL"),
		AppDatabaseURL: os.Getenv("CONTABB_APP_DATABASE_URL"),
		SinRLS:         os.Getenv("CONTABB_SIN_RLS") == "1",
		Dominio:        strings.ToLower(os.Getenv("CONTABB_DOMINIO")),
		Addr:           os.Getenv("CONTABB_ADDR"),
		HTTPS:          os.Getenv("CONTABB_HTTPS") == "1",
		Decolecta:      os.Getenv("CONTABB_DECOLECTA_TOKEN"),
		ClaveMaestra:   os.Getenv("CONTABB_CLAVE_MAESTRA"),
		IAProyecto:     os.Getenv("CONTABB_IA_PROYECTO"),
		IARegion:       os.Getenv("CONTABB_IA_REGION"),
		IAModelo:       os.Getenv("CONTABB_IA_MODELO"),
		IACredenciales: os.Getenv("CONTABB_IA_CREDENCIALES"),
		IAClave:        os.Getenv("CONTABB_IA_CLAVE"),
		SMTPServidor:   os.Getenv("CONTABB_SMTP_SERVIDOR"),
		SMTPPuerto:     os.Getenv("CONTABB_SMTP_PUERTO"),
		SMTPUsuario:    os.Getenv("CONTABB_SMTP_USUARIO"),
		SMTPClave:      os.Getenv("CONTABB_SMTP_CLAVE"),
		SMTPRemitente:  os.Getenv("CONTABB_SMTP_REMITENTE"),
	}
	if c.Addr == "" {
		c.Addr = "127.0.0.1:8080"
	}
	if c.DatabaseURL == "" {
		return c, errors.New("falta CONTABB_DATABASE_URL (defínela en el entorno o en .env)")
	}
	return c, nil
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, strings.Trim(strings.TrimSpace(v), `"`))
		}
	}
}
