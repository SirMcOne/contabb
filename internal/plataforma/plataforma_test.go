package plataforma

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"contabb/internal/correo"
	"contabb/internal/db"
	"contabb/internal/money"
	"contabb/internal/secreto"
)

func day(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func setup(t *testing.T) (*Service, context.Context) {
	t.Helper()
	url := os.Getenv("CONTABB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CONTABB_TEST_DATABASE_URL no definido")
	}
	ctx := context.Background()
	owner, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	if _, err := owner.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	caja, err := secreto.New(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	return New(owner, caja), ctx
}

type buzon struct {
	cfg  []correo.Config
	msgs []correo.Mensaje
	err  error
}

func (b *buzon) enviar(ctx context.Context, c correo.Config, m correo.Mensaje) error {
	b.cfg, b.msgs = append(b.cfg, c), append(b.msgs, m)
	return b.err
}

func TestLicenciasYPagos(t *testing.T) {
	s, ctx := setup(t)
	k, err := s.RegistrarContacto(ctx, Contacto{Nombre: "Ana Pérez", Correo: "ana@empresa.pe", Pais: "PE", Telefono: "987654321"})
	if err != nil {
		t.Fatal(err)
	}
	l := Licencia{Codigo: "Acme", Nombre: " acme  sac ", Plan: "mype", Activo: true, Cuota: 15000, Moneda: "PEN", Periodicidad: "mensual",
		ContactoCorreo: "ana@empresa.pe"}
	id, err := s.GuardarLicencia(ctx, l, k)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Licencia(ctx, id)
	if err != nil || got.Codigo != "acme" || got.Nombre != "ACME SAC" || got.Vence != nil || got.Situacion(day("2026-11-05")) != "sin-fecha" {
		t.Fatalf("%+v %v", got, err)
	}
	if c, _ := s.Contacto(ctx, k); c.Estado != "atendido" || c.Licencia != "acme" {
		t.Errorf("request not linked: %+v", c)
	}
	if _, err := s.GuardarLicencia(ctx, Licencia{Codigo: "acme", Nombre: "Otra", Plan: "mype", Moneda: "PEN", Periodicidad: "mensual"}, 0); err == nil ||
		!strings.Contains(err.Error(), "ya existe") {
		t.Errorf("repeated code: %v", err)
	}

	// the administrator, behind the licence's row-level security
	if err := s.GuardarAdmin(ctx, id, "admin", "", "clave-segura"); err != nil {
		t.Fatal(err)
	}
	if us, _ := s.Usuarios(ctx, id); len(us) != 1 || us[0].Alias != "ADMIN" || !us[0].EsAdmin {
		t.Errorf("users %+v", us)
	}
	if got, _ := s.Licencia(ctx, id); got.Usuarios != 1 {
		t.Errorf("count %+v", got)
	}

	// payments move the due date forward, never back
	p := Pago{LicenciaID: id, Fecha: day("2026-11-01"), Desde: day("2026-11-01"), Hasta: day("2026-11-30"), Importe: 15000, Moneda: "PEN"}
	if err := s.RegistrarPago(ctx, 0, p); err == nil {
		t.Error("payment without a console user accepted") // usuario_id 0 breaks the foreign key
	}
	if err := s.GuardarUsuario(ctx, "ceo@nteccorp.com", "CEO", "una-clave-larga"); err != nil {
		t.Fatal(err)
	}
	se, err := s.Ingresar(ctx, "CEO@nteccorp.com ", "una-clave-larga")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RegistrarPago(ctx, se.UsuarioID, p); err != nil {
		t.Fatal(err)
	}
	dic := p
	dic.Desde, dic.Hasta = day("2026-12-01"), day("2026-12-31")
	if err := s.RegistrarPago(ctx, se.UsuarioID, dic); err != nil {
		t.Fatal(err)
	}
	viejo := p
	viejo.Desde, viejo.Hasta = day("2026-10-01"), day("2026-10-31")
	if err := s.RegistrarPago(ctx, se.UsuarioID, viejo); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Licencia(ctx, id); got.Vence == nil || !got.Vence.Equal(day("2026-12-31")) || got.Situacion(day("2026-12-28")) != "por-vencer" ||
		got.Situacion(day("2027-01-01")) != "vencida" || got.Situacion(day("2026-11-05")) != "al-dia" {
		t.Errorf("due date %v", got.Vence)
	}
	pagos, _ := s.Pagos(ctx, id)
	if len(pagos) != 3 || pagos[0].Usuario != "CEO" {
		t.Fatalf("payments %+v", pagos)
	}
	// deleting the payment that set the due date takes it back
	var diciembre int
	for _, x := range pagos {
		if x.Hasta.Equal(day("2026-12-31")) {
			diciembre = x.ID
		}
	}
	if lic, err := s.EliminarPago(ctx, diciembre); err != nil || lic != id {
		t.Fatal(lic, err)
	}
	if got, _ := s.Licencia(ctx, id); !got.Vence.Equal(day("2026-11-30")) {
		t.Errorf("due date after delete %v", got.Vence)
	}
	r, err := s.Resumen(ctx, day("2026-11-25"))
	if err != nil || r.Activas != 1 || r.PorVencer != 1 || r.Vencidas != 0 || len(r.CobradoMes) != 1 || r.CobradoMes[0].Importe != money.Amount(30000) {
		t.Errorf("summary %+v %v", r, err)
	}

	// console sessions
	if _, err := s.Ingresar(ctx, "ceo@nteccorp.com", "otra"); !errors.Is(err, ErrCredenciales) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := s.Ingresar(ctx, "nadie@nteccorp.com", "una-clave-larga"); !errors.Is(err, ErrCredenciales) {
		t.Errorf("unknown user: %v", err)
	}
	if got, err := s.Sesion(ctx, se.Token); err != nil || got.Correo != "ceo@nteccorp.com" || got.CSRF != se.CSRF {
		t.Errorf("session %+v %v", got, err)
	}
	// a new password closes the sessions
	s.GuardarUsuario(ctx, "ceo@nteccorp.com", "CEO", "otra-clave-larga")
	if _, err := s.Sesion(ctx, se.Token); err == nil {
		t.Error("session survived the password change")
	}
}

func TestCorreoDemo(t *testing.T) {
	s, ctx := setup(t)
	b := &buzon{}
	s.Enviar = b.enviar
	lic, err := s.GuardarLicencia(ctx, Licencia{Codigo: "demo", Nombre: "Demo", Plan: "mype", Activo: true, Moneda: "PEN", Periodicidad: "mensual"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.GuardarAdmin(ctx, lic, "admin", "", "clave-admin")
	cfg := Config{SMTPServidor: "smtp.ejemplo.com", SMTPPuerto: 465, SMTPUsuario: "ventas@nteccorp.com", SMTPRemitente: "ventas@nteccorp.com",
		SMTPNombre: "contabb", AvisoCorreo: "ceo@nteccorp.com", DemoActivo: true, DemoLicencia: "DEMO", DemoUsuario: "invitado",
		DemoURL: "https://contabb.com/login", DemoAsunto: "Demo para {nombre}", DemoMensaje: "Hola {nombre}\nLicencia {licencia} · {usuario} · {clave}\n{url}"}
	// the demo user must exist and not be the administrator
	if err := s.GuardarConfig(ctx, cfg, "smtp-secreto", "demo2026x"); err == nil || !strings.Contains(err.Error(), "no existe el usuario INVITADO") {
		t.Fatalf("missing user: %v", err)
	}
	cfg.DemoUsuario = "admin"
	if err := s.GuardarConfig(ctx, cfg, "smtp-secreto", "demo2026x"); err == nil || !strings.Contains(err.Error(), "administrador") {
		t.Fatalf("admin as demo user: %v", err)
	}
	if _, err := s.pool.Exec(db.ConLicencia(ctx, lic), `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash) VALUES ($1, 'INVITADO', 'Invitado', 'x')`, lic); err != nil {
		t.Fatal(err)
	}
	// another licence with a user of the same alias: the owner's role skips
	// row-level security, so it must stay untouched by an explicit filter
	otra, err := s.GuardarLicencia(ctx, Licencia{Codigo: "otra", Nombre: "Otra", Plan: "mype", Activo: true, Moneda: "PEN", Periodicidad: "mensual"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(db.ConLicencia(ctx, otra), `INSERT INTO usuarios (licencia_id, alias, nombre, password_hash) VALUES ($1, 'INVITADO', 'Otro', 'intacta')`,
		otra); err != nil {
		t.Fatal(err)
	}
	cfg.DemoUsuario = "invitado"
	if err := s.GuardarConfig(ctx, cfg, "smtp-secreto", "demo2026x"); err != nil {
		t.Fatal(err)
	}
	var ajena string
	s.pool.QueryRow(ctx, `SELECT password_hash FROM usuarios WHERE licencia_id = $1`, otra).Scan(&ajena)
	if ajena != "intacta" {
		t.Error("the demo password reached another licence's user")
	}
	if us, _ := s.Usuarios(ctx, otra); len(us) != 1 || us[0].Nombre != "Otro" {
		t.Errorf("users of another licence: %+v", us)
	}
	if l, _ := s.Licencia(ctx, lic); l.Usuarios != 2 {
		t.Errorf("users counted across licences: %d", l.Usuarios)
	}
	got, err := s.Config(ctx)
	if err != nil || !got.TieneSMTPClave || !got.TieneDemoClave || got.Correo().Clave != "smtp-secreto" || got.DemoUsuario != "INVITADO" {
		t.Fatalf("config %+v %v", got, err)
	}
	// stored sealed, not in clear
	var crudo []byte
	s.pool.QueryRow(ctx, `SELECT smtp_clave FROM plataforma_config`).Scan(&crudo)
	if strings.Contains(string(crudo), "smtp-secreto") {
		t.Error("password stored in clear")
	}
	// the demo password was set on the user
	var hash string
	s.pool.QueryRow(ctx, `SELECT password_hash FROM usuarios WHERE licencia_id = $1 AND alias = 'INVITADO'`, lic).Scan(&hash)
	if hash == "x" {
		t.Error("demo password not set on the user")
	}
	// saving without passwords keeps them
	if err := s.GuardarConfig(ctx, cfg, "", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Config(ctx); got.Correo().Clave != "smtp-secreto" || !got.TieneDemoClave {
		t.Error("passwords lost")
	}

	k, err := s.RegistrarContacto(ctx, Contacto{Nombre: "Luis <b>Ríos</b>", Correo: "luis@cliente.pe", Mensaje: "Somos 3 empresas"})
	if err != nil {
		t.Fatal(err)
	}
	s.Atender(k)
	if len(b.msgs) != 2 {
		t.Fatalf("%d messages", len(b.msgs))
	}
	demo, aviso := b.msgs[0], b.msgs[1]
	if demo.Para[0] != "luis@cliente.pe" || demo.Asunto != "Demo para Luis <b>Ríos</b>" || demo.ResponderA != "ceo@nteccorp.com" ||
		!strings.Contains(demo.HTML, "Licencia demo · INVITADO · demo2026x<br>https://contabb.com/login") ||
		!strings.Contains(demo.HTML, "Luis &lt;b&gt;Ríos&lt;/b&gt;") {
		t.Errorf("demo mail %+v", demo)
	}
	if aviso.Para[0] != "ceo@nteccorp.com" || aviso.ResponderA != "luis@cliente.pe" || !strings.Contains(aviso.HTML, "Somos 3 empresas") {
		t.Errorf("notice %+v", aviso)
	}
	if b.cfg[0].Clave != "smtp-secreto" || b.cfg[0].Puerto != 465 {
		t.Errorf("account %+v", b.cfg[0])
	}
	if c, _ := s.Contacto(ctx, k); c.DemoEnviado == nil || c.DemoError != "" {
		t.Errorf("not recorded: %+v", c)
	}
	// a failure is recorded on the request
	b.err = errors.New("buzón lleno")
	if err := s.EnviarDemo(ctx, k); err == nil {
		t.Error("failure not reported")
	}
	if c, _ := s.Contacto(ctx, k); c.DemoError != "buzón lleno" {
		t.Errorf("failure not recorded: %+v", c)
	}
	// without automatic sending only the notice goes out
	b.err, b.msgs = nil, nil
	cfg.DemoActivo = false
	s.GuardarConfig(ctx, cfg, "", "")
	k2, _ := s.RegistrarContacto(ctx, Contacto{Nombre: "Eva", Correo: "eva@cliente.pe"})
	s.Atender(k2)
	if len(b.msgs) != 1 || b.msgs[0].Para[0] != "ceo@nteccorp.com" {
		t.Errorf("messages without demo: %+v", b.msgs)
	}
	if lista, _ := s.Contactos(ctx, "nuevo"); len(lista) != 2 || lista[0].ID != k2 {
		t.Errorf("list %+v", lista)
	}
	if err := s.SeguirContacto(ctx, k2, "descartado", " spam "); err != nil {
		t.Fatal(err)
	}
	if err := s.SeguirContacto(ctx, k2, "otro", ""); err == nil {
		t.Error("bad state accepted")
	}
}
