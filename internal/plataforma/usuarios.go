package plataforma

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"contabb/internal/password"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// Sesion is a signed-in console user.
type Sesion struct {
	Token, CSRF string
	UsuarioID   int
	Nombre      string
	Correo      string
}

// SesionTTL is how long a console session lasts without signing in again.
const SesionTTL = 12 * time.Hour

// hashFalso is compared when the e-mail is unknown.
var hashFalso = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte(token()), bcrypt.DefaultCost)
	return h
})

// ErrCredenciales is a wrong e-mail or password.
var ErrCredenciales = errors.New("correo o clave incorrectos")

func token() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// GuardarUsuario creates a console user or resets its password.
func (s *Service) GuardarUsuario(ctx context.Context, correo, nombre, clave string) error {
	correo = strings.ToLower(strings.TrimSpace(correo))
	if !correoValido(correo) {
		return errors.New("correo inválido")
	}
	if len(clave) < 12 {
		return errors.New("la clave de la consola debe tener al menos 12 caracteres")
	}
	if nombre = strings.TrimSpace(nombre); nombre == "" {
		nombre = correo
	}
	hash, err := password.Hash(clave)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO plataforma_usuarios (correo, nombre, password_hash) VALUES ($1, $2, $3)
		ON CONFLICT (correo) DO UPDATE SET password_hash = EXCLUDED.password_hash, nombre = EXCLUDED.nombre, activo = true`, correo, nombre, hash)
	if err == nil {
		// a new password closes the open sessions
		_, err = s.pool.Exec(ctx, `DELETE FROM plataforma_sesiones WHERE usuario_id = (SELECT id FROM plataforma_usuarios WHERE correo = $1)`, correo)
	}
	return err
}

// Ingresar checks the credentials and opens a session.
func (s *Service) Ingresar(ctx context.Context, correo, clave string) (Sesion, error) {
	correo = strings.ToLower(strings.TrimSpace(correo))
	se := Sesion{Correo: correo}
	var hash string
	err := s.pool.QueryRow(ctx, `SELECT id, nombre, password_hash FROM plataforma_usuarios WHERE correo = $1 AND activo`, correo).
		Scan(&se.UsuarioID, &se.Nombre, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		// same work as a wrong password, so timing does not tell which e-mails exist
		bcrypt.CompareHashAndPassword(hashFalso(), []byte(clave))
		return se, ErrCredenciales
	}
	if err != nil {
		return se, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(clave)) != nil {
		return se, ErrCredenciales
	}
	se.Token, se.CSRF = token(), token()
	if _, err := s.pool.Exec(ctx, `INSERT INTO plataforma_sesiones (token, usuario_id, csrf, expira) VALUES ($1, $2, $3, $4)`,
		se.Token, se.UsuarioID, se.CSRF, time.Now().Add(SesionTTL)); err != nil {
		return se, err
	}
	s.pool.Exec(ctx, `DELETE FROM plataforma_sesiones WHERE expira < now()`)
	return se, nil
}

// Sesion loads an open session.
func (s *Service) Sesion(ctx context.Context, tok string) (Sesion, error) {
	se := Sesion{Token: tok}
	err := s.pool.QueryRow(ctx, `SELECT s.csrf, u.id, u.nombre, u.correo FROM plataforma_sesiones s
		JOIN plataforma_usuarios u ON u.id = s.usuario_id WHERE s.token = $1 AND s.expira > now() AND u.activo`, tok).
		Scan(&se.CSRF, &se.UsuarioID, &se.Nombre, &se.Correo)
	return se, err
}

func (s *Service) Salir(ctx context.Context, tok string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM plataforma_sesiones WHERE token = $1`, tok)
	return err
}
