package planilla

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Autor is the console user who changes the legislation.
type Autor struct {
	ID     int
	Nombre string // name and e-mail, kept in the log as they were
}

// Kinds of change in the log.
const (
	AccionAlta   = "alta"
	AccionCambio = "cambio"
	AccionBaja   = "baja"
)

// registrar runs cambio in a transaction and logs the row that fila
// selects ("tabla t WHERE ...", with args) as it was before and after;
// nothing is logged when the row did not change.
func (s *Service) registrar(ctx context.Context, autor Autor, pais, objeto, clave, fila string, args []any, cambio func(pgx.Tx) error) error {
	if autor.Nombre == "" {
		return errors.New("falta quién hace el cambio")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	leer := func() ([]byte, error) {
		var b []byte
		err := tx.QueryRow(ctx, `SELECT to_jsonb(t) - 'pais' FROM `+fila, args...).Scan(&b)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return b, err
	}
	antes, err := leer()
	if err != nil {
		return err
	}
	if err := cambio(tx); err != nil {
		return err
	}
	despues, err := leer()
	if err != nil {
		return err
	}
	if bytes.Equal(antes, despues) {
		return tx.Commit(ctx)
	}
	accion := AccionCambio
	switch {
	case antes == nil:
		accion = AccionAlta
	case despues == nil:
		accion = AccionBaja
	}
	var usuario *int
	if autor.ID > 0 {
		usuario = &autor.ID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO laboral_bitacora (pais, usuario_id, usuario, objeto, clave, accion, anterior, nuevo)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, pais, usuario, autor.Nombre, objeto, clave, accion, antes, despues); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Cambio is a field that changed: its name and both values in words.
type Cambio struct{ Campo, Antes, Despues string }

// Registro is an entry of the change log.
type Registro struct {
	Momento         time.Time
	Usuario, Objeto string
	Clave, Accion   string
	Cambios         []Cambio
}

var nombresCampo = map[string]string{"valor": "Valor", "aporte": "Aporte %", "prima": "Prima %", "comision_flujo": "Comisión flujo %",
	"comision_mixta": "Comisión mixta %", "comision_saldo": "Comisión saldo %", "tope": "Tope", "nombre": "Nombre",
	"gratificacion": "Gratificación", "cts_dias": "CTS (días)", "vacaciones_dias": "Vacaciones (días)",
	"asignacion_familiar": "Asignación familiar", "indemnizacion_dias": "Indemnización (días por año)",
	"indemnizacion_tope": "Tope de indemnización (días)", "utilidades": "Utilidades", "calculo_especial": "Cálculo propio",
	"notas": "Notas", "activo": "Activo", "descripcion": "Descripción"}

// Keys that identify the row; they are already in Clave.
var camposClave = map[string]bool{"clave": true, "codigo": true, "desde": true, "fecha": true}

var nombresObjeto = map[string]string{"parametro": "Valor legal", "afp": "AFP", "regimen": "Régimen", "feriado": "Feriado"}

// NombreObjeto is what a log entry is about, in words.
func NombreObjeto(o string) string { return nombresObjeto[o] }

// Bitacora lists the latest changes of a country's legislation.
func (s *Service) Bitacora(ctx context.Context, pais string, limite int) ([]Registro, error) {
	rows, err := s.pool.Query(ctx, `SELECT momento, usuario, objeto, clave, accion, anterior, nuevo FROM laboral_bitacora
		WHERE pais=$1 ORDER BY momento DESC, id DESC LIMIT $2`, pais, limite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Registro, error) {
		var g Registro
		var antes, despues []byte
		if err := r.Scan(&g.Momento, &g.Usuario, &g.Objeto, &g.Clave, &g.Accion, &antes, &despues); err != nil {
			return g, err
		}
		g.Cambios = diferencias(antes, despues)
		return g, nil
	})
}

// diferencias lists the fields whose value differs between two rows.
func diferencias(antes, despues []byte) []Cambio {
	leer := func(b []byte) map[string]any {
		m := map[string]any{}
		if len(b) > 0 {
			d := json.NewDecoder(bytes.NewReader(b))
			d.UseNumber()
			d.Decode(&m)
		}
		return m
	}
	a, d := leer(antes), leer(despues)
	campos := map[string]bool{}
	for k := range a {
		campos[k] = true
	}
	for k := range d {
		campos[k] = true
	}
	var out []Cambio
	for k := range campos {
		if camposClave[k] {
			continue
		}
		va, vd := enPalabras(a[k]), enPalabras(d[k])
		if va == vd {
			continue
		}
		nombre := nombresCampo[k]
		if nombre == "" {
			nombre = k
		}
		out = append(out, Cambio{nombre, va, vd})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Campo < out[j].Campo })
	return out
}

func enPalabras(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "sí"
		}
		return "no"
	case json.Number:
		s := x.String()
		if strings.Contains(s, ".") {
			s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
		}
		return s
	case string:
		return x
	}
	return fmt.Sprint(v)
}
