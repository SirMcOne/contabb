package ia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"contabb/internal/db"
)

// MaxFilas caps the rows returned (and sent to the summary).
const MaxFilas = 500

// esquema describes, for the model, only what contabb_ia can read.
const esquema = `Base PostgreSQL de un sistema contable peruano (PCGE). Importes numeric con 2 decimales.
Tablas (todas filtradas ya por la licencia del usuario; filtre SIEMPRE por empresa_id = :empresa):
- empresas(id, codigo, nombre, ruc, pais)
- cuentas(empresa_id, codigo, descripcion, imputable, tipo_cuenta, nivel_saldo, tipo_anexo, requiere_cc, cta_cargo, cta_abono, activo)
  Plan de cuentas: clase = primer dígito del código (1-5 balance, 6 gastos, 7 ingresos, 9 costos por destino). 12 cuentas por cobrar, 42 por pagar, 40 tributos, 10 caja y bancos.
- anexos(empresa_id, tipo, codigo, descripcion, ruc, moneda, direccion, ubigeo, email, activo) clientes (tipo C), proveedores (P) y otros auxiliares.
- comprobantes(id, empresa_id, anio, mes, subdiario, numero, fecha, moneda 'MN'|'US', tipo_conversion, tipo_cambio, glosa, estado 'V' vigente|'A' anulado, origen)
  Asientos contables. Use solo estado = 'V'. mes 0 = apertura.
- comprobante_lineas(comprobante_id, secuencia, empresa_id, cuenta, anexo_tipo, anexo_codigo, centro_costo, dh 'D' debe|'H' haber, importe, importe_mn, importe_us, tipo_doc, num_doc, fecha_doc, fecha_ven, glosa, automatica)
  Saldo de una cuenta en soles = SUM(CASE dh WHEN 'D' THEN importe_mn ELSE -importe_mn END). Gastos: clase 6 al debe; ventas: clase 70 al haber.
- registros(id, empresa_id, comprobante_id, libro 'C' compras|'V' ventas, anio, mes, fecha_emision, fecha_venc, tipo_doc, serie, numero, doc_identidad_tipo, doc_identidad, razon_social, moneda, tipo_cambio, exportacion, base, igv, no_gravado, isc, icbper, otros, total, validez: estado en SUNAT '1' aceptado, '2' anulado, '3' autorizado, '0' no existe, '' sin consultar)
  Registro de compras y ventas en soles; notas de crédito en negativo.
- cpe(id, empresa_id, tipo '01' factura|'03' boleta|'07' nota de crédito|'08' nota de débito, serie, numero, fecha_emision, cliente_doc, cliente_nombre, moneda, total, estado, comprobante_id)
  Comprobantes electrónicos emitidos; estado 'aceptado' es válido.
- tablas_generales(empresa_id, tabla, clave, descripcion, codigo_fiscal) tabla: subdiarios, monedas, centros_costo, tipos_documento, tipos_anexo.
- periodos(empresa_id, anio, mes, cerrado)
- tipos_cambio(moneda, fecha, compra, venta)
- ubigeos(pais, codigo, departamento, provincia, distrito) códigos de distrito; anexos.ubigeo = ubigeos.codigo.`

const instrucciones = `Eres un analista contable que escribe consultas SQL para PostgreSQL.
Responde SOLO un objeto JSON: {"sql": "...", "explicacion": "..."}.
Reglas: una sola sentencia SELECT (o WITH ... SELECT), sin punto y coma, sin comentarios, sin modificar datos.
Usa solo las tablas y columnas del esquema. Filtra por empresa_id = :empresa (literal, se reemplaza).
Para "este año" usa :anio y para "este mes" :mes. Ordena el resultado y limita a 200 filas.
Pon nombres de columna legibles en español con alias. Si la pregunta no se puede responder con estos datos,
devuelve "sql": "" y explica por qué en "explicacion". La explicación va en español, breve.`

const instruccionesCFO = `Eres el CFO virtual de la empresa. Con la pregunta y el resultado (JSON) escribe un
resumen ejecutivo en español, claro y breve (máximo 250 palabras): cifras clave, variaciones, causas probables,
alertas y una recomendación. No inventes datos que no estén en el resultado; si faltan, dilo.`

// Service runs natural-language questions.
type Service struct {
	pool   *pgxpool.Pool
	modelo Modelo
}

func New(pool *pgxpool.Pool, m Modelo) *Service { return &Service{pool: pool, modelo: m} }

// Contexto identifies who asks.
type Contexto struct {
	EmpresaID  int
	UsuarioID  int
	Empresas   []int // companies the user may see
	Anio, Mes  int
	Enterprise bool // licence plan: adds the executive summary
}

// Respuesta is the answer shown to the user.
type Respuesta struct {
	SQL         string
	Explicacion string
	Columnas    []string
	Filas       [][]string
	Truncado    bool
	Resumen     string
}

// Preguntar turns a question into SQL, runs it and, for Enterprise
// licences, adds an executive summary.
func (s *Service) Preguntar(ctx context.Context, c Contexto, pregunta string) (*Respuesta, error) {
	pregunta = strings.TrimSpace(pregunta)
	if pregunta == "" || len([]rune(pregunta)) > 500 {
		return nil, ErrUsuario("escriba una pregunta de hasta 500 caracteres")
	}
	raw, err := s.modelo.Generar(ctx, instrucciones+"\n\n"+esquema, pregunta, true)
	if err != nil {
		s.bitacora(ctx, c, pregunta, "", 0, err.Error())
		return nil, err
	}
	var g struct {
		SQL         string `json:"sql"`
		Explicacion string `json:"explicacion"`
	}
	if err := json.Unmarshal([]byte(limpiarJSON(raw)), &g); err != nil {
		s.bitacora(ctx, c, pregunta, "", 0, "respuesta del modelo ilegible")
		return nil, errors.New("la IA no devolvió una consulta válida; reformule la pregunta")
	}
	r := &Respuesta{Explicacion: g.Explicacion}
	if strings.TrimSpace(g.SQL) == "" {
		s.bitacora(ctx, c, pregunta, "", 0, "sin consulta: "+g.Explicacion)
		return r, nil
	}
	sql := strings.NewReplacer(":empresa", strconv.Itoa(c.EmpresaID), ":anio", strconv.Itoa(c.Anio), ":mes", strconv.Itoa(c.Mes)).Replace(g.SQL)
	r.SQL = sql
	if err := Validar(sql); err != nil {
		s.bitacora(ctx, c, pregunta, sql, 0, err.Error())
		return r, err
	}
	if err := s.ejecutar(ctx, c, sql, r); err != nil {
		s.bitacora(ctx, c, pregunta, sql, 0, err.Error())
		return r, ErrUsuario("la consulta no se pudo ejecutar: " + err.Error())
	}
	s.bitacora(ctx, c, pregunta, sql, len(r.Filas), "")
	if c.Enterprise && len(r.Filas) > 0 {
		datos, _ := json.Marshal(map[string]any{"columnas": r.Columnas, "filas": r.Filas})
		if resumen, err := s.modelo.Generar(ctx, instruccionesCFO, "Pregunta: "+pregunta+"\nResultado: "+string(datos), false); err == nil {
			r.Resumen = strings.TrimSpace(resumen)
		}
	}
	return r, nil
}

// ErrUsuario is an error worth showing as is.
type ErrUsuario string

func (e ErrUsuario) Error() string { return string(e) }

func limpiarJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	return strings.TrimSpace(strings.TrimSuffix(s, "```"))
}

// Validar accepts a single SELECT (or WITH … SELECT) without comments or
// statement separators. The read-only transaction and the contabb_ia role
// are the real barriers; this keeps the request simple and auditable.
func Validar(sql string) error {
	s := strings.TrimSpace(sql)
	s = strings.TrimSuffix(s, ";")
	l := strings.ToLower(s)
	switch {
	case s == "":
		return ErrUsuario("consulta vacía")
	case strings.Contains(s, ";"):
		return ErrUsuario("la consulta tiene más de una sentencia")
	case strings.Contains(s, "--") || strings.Contains(s, "/*"):
		return ErrUsuario("la consulta tiene comentarios")
	case !strings.HasPrefix(l, "select") && !strings.HasPrefix(l, "with"):
		return ErrUsuario("solo se permiten consultas SELECT")
	}
	for _, prohibido := range []string{"pg_sleep", "pg_read", "pg_ls_", "lo_import", "lo_export", "dblink", "copy ", "set_config", "current_setting"} {
		if strings.Contains(l, prohibido) {
			return ErrUsuario("la consulta usa una función no permitida: " + strings.TrimSpace(prohibido))
		}
	}
	return nil
}

// ejecutar runs the query as contabb_ia inside a read-only transaction with
// a time limit, limited to the user's companies.
func (s *Service) ejecutar(ctx context.Context, c Contexto, sql string, r *Respuesta) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	empresas := make([]string, len(c.Empresas))
	for i, e := range c.Empresas {
		empresas[i] = strconv.Itoa(e)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.empresas', $1, true), set_config('statement_timeout', '5000', true)`,
		strings.Join(empresas, ",")); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+db.IARole); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT * FROM ("+strings.TrimSuffix(strings.TrimSpace(sql), ";")+") AS consulta LIMIT "+strconv.Itoa(MaxFilas+1))
	if err != nil {
		return err
	}
	defer rows.Close()
	for _, f := range rows.FieldDescriptions() {
		r.Columnas = append(r.Columnas, f.Name)
	}
	for rows.Next() {
		if len(r.Filas) == MaxFilas {
			r.Truncado = true
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return err
		}
		fila := make([]string, len(vals))
		for i, v := range vals {
			fila[i] = texto(v)
		}
		r.Filas = append(r.Filas, fila)
	}
	return rows.Err()
}

func texto(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 {
			return x.Format("2006-01-02")
		}
		return x.Format("2006-01-02 15:04")
	case json.Marshaler: // pgtype.Numeric and friends
		b, err := x.MarshalJSON()
		if err == nil {
			return strings.Trim(string(b), `"`)
		}
	}
	return fmt.Sprint(v)
}

func (s *Service) bitacora(ctx context.Context, c Contexto, pregunta, sql string, filas int, errMsg string) {
	var empresa, usuario *int
	if c.EmpresaID != 0 {
		empresa = &c.EmpresaID
	}
	if c.UsuarioID != 0 {
		usuario = &c.UsuarioID
	}
	s.pool.Exec(ctx, `INSERT INTO ia_consultas (empresa_id, usuario_id, pregunta, sql, filas, error) VALUES ($1,$2,$3,$4,$5,$6)`,
		empresa, usuario, pregunta, sql, filas, errMsg)
}
