package facturacion

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
	"contabb/internal/money"
)

// The customer's link to an order shows it without signing in and lets the
// customer upload payment evidence. The token is the only key: revoking it
// (or voiding the order) ends the access.

// MaxEvidencia is the size limit of an uploaded payment evidence.
const MaxEvidencia = 5 << 20

// maxEvidencias caps the evidence one order may receive.
const maxEvidencias = 20

// TiposEvidencia are the accepted file types of a payment evidence.
var TiposEvidencia = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "application/pdf": ".pdf"}

// MediosPago are the ways a customer reports having paid.
var MediosPago = []string{"Transferencia", "Depósito", "Yape", "Plin", "Tarjeta", "Efectivo", "Otro"}

// CompartirOrden returns the token of an order's link, creating it the
// first time.
func (s *Service) CompartirOrden(ctx context.Context, empresa int, id int64) (string, error) {
	o, err := s.Orden(ctx, empresa, id)
	if err != nil {
		return "", err
	}
	if o.Estado == OrdenAnulada {
		return "", contab.ValidationError{"la orden está anulada"}
	}
	if o.Enlace != "" {
		return o.Enlace, nil
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	_, err = s.pool.Exec(ctx, `UPDATE ordenes_venta SET enlace=$3 WHERE id=$1 AND empresa_id=$2 AND enlace IS NULL`, id, empresa, token)
	if err != nil {
		return "", err
	}
	o, err = s.Orden(ctx, empresa, id)
	return o.Enlace, err
}

// RevocarEnlace disables an order's link; sharing it again makes a new one.
func (s *Service) RevocarEnlace(ctx context.Context, empresa int, id int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE ordenes_venta SET enlace=NULL WHERE id=$1 AND empresa_id=$2`, id, empresa)
	return err
}

// OrdenPorEnlace finds the order of a link, with its company. The context
// must carry the link's licence.
func (s *Service) OrdenPorEnlace(ctx context.Context, token string) (Orden, int, error) {
	var empresa int
	var id int64
	if len(token) < 20 {
		return Orden{}, 0, pgx.ErrNoRows
	}
	err := s.pool.QueryRow(ctx, `SELECT o.empresa_id, o.id FROM ordenes_venta o JOIN licencias l ON l.id = o.licencia_id
		WHERE o.enlace=$1 AND NOT o.anulada AND l.activo`, token).Scan(&empresa, &id)
	if err != nil {
		return Orden{}, 0, err
	}
	o, err := s.Orden(ctx, empresa, id)
	return o, empresa, err
}

// PagoOrden is a payment evidence of an order.
type PagoOrden struct {
	ID            int64
	OrdenID       int64
	Fecha         time.Time
	Importe       money.Amount
	Medio         string
	Operacion     string
	Comentario    string
	ArchivoNombre string
	ArchivoTipo   string
	Estado        string // pendiente, aceptado, rechazado
	Nota          string // the reviewer's
	Revisor       string
	Creado        time.Time
}

// RegistrarPago stores a payment evidence the customer uploaded.
func (s *Service) RegistrarPago(ctx context.Context, empresa int, orden int64, p PagoOrden, archivo []byte) error {
	var errs contab.ValidationError
	if p.Fecha.IsZero() || p.Fecha.After(time.Now().AddDate(0, 0, 1)) {
		errs = append(errs, "indique la fecha del pago")
	}
	if p.Importe <= 0 {
		errs = append(errs, "indique el importe pagado")
	}
	if len(archivo) == 0 {
		errs = append(errs, "adjunte el comprobante del pago (imagen o PDF)")
	} else if len(archivo) > MaxEvidencia {
		errs = append(errs, fmt.Sprintf("el archivo supera los %d MB", MaxEvidencia>>20))
	}
	tipo := http.DetectContentType(archivo)
	if _, ok := TiposEvidencia[tipo]; len(archivo) > 0 && !ok {
		errs = append(errs, "el archivo debe ser una imagen (JPG, PNG o WEBP) o un PDF")
	}
	medio := ""
	for _, m := range MediosPago {
		if m == p.Medio {
			medio = m
		}
	}
	if medio == "" {
		errs = append(errs, "elija el medio de pago")
	}
	if len(errs) > 0 {
		return errs
	}
	nombre := strings.TrimSpace(p.ArchivoNombre)
	if i := strings.LastIndexAny(nombre, `/\`); i >= 0 {
		nombre = nombre[i+1:]
	}
	if len(nombre) > 120 {
		nombre = nombre[:120]
	}
	if nombre == "" {
		nombre = "evidencia" + TiposEvidencia[tipo]
	}
	recorta := func(s string, n int) string {
		s = strings.TrimSpace(s)
		if r := []rune(s); len(r) > n {
			return string(r[:n])
		}
		return s
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7105, $1)`, empresa); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM ordenes_venta_pagos WHERE orden_id=$1`, orden).Scan(&n); err != nil {
		return err
	}
	if n >= maxEvidencias {
		return contab.ValidationError{"la orden ya tiene el máximo de evidencias: comuníquese con el vendedor"}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ordenes_venta_pagos (empresa_id, orden_id, fecha, importe, medio, operacion, comentario, archivo,
			archivo_nombre, archivo_tipo) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		empresa, orden, p.Fecha, p.Importe, medio, recorta(p.Operacion, 60), recorta(p.Comentario, 500), archivo, nombre, tipo); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PagosOrden lists an order's payment evidence, newest first.
func (s *Service) PagosOrden(ctx context.Context, empresa int, orden int64) ([]PagoOrden, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.orden_id, p.fecha, p.importe, p.medio, p.operacion, p.comentario, p.archivo_nombre,
			p.archivo_tipo, p.estado, p.nota, COALESCE(u.nombre, ''), p.creado
		FROM ordenes_venta_pagos p LEFT JOIN usuarios u ON u.id = p.revisado_por
		WHERE p.empresa_id=$1 AND p.orden_id=$2 ORDER BY p.creado DESC`, empresa, orden)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PagoOrden])
}

// PagosPorRevisar counts the evidence still to review, by order.
func (s *Service) PagosPorRevisar(ctx context.Context, empresa int) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT orden_id, count(*) FROM ordenes_venta_pagos WHERE empresa_id=$1 AND estado='pendiente' GROUP BY 1`, empresa)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		m[id] = n
	}
	return m, rows.Err()
}

// ArchivoPago returns the file of an evidence of the order.
func (s *Service) ArchivoPago(ctx context.Context, empresa int, orden, id int64) ([]byte, string, string, error) {
	var b []byte
	var nombre, tipo string
	err := s.pool.QueryRow(ctx, `SELECT archivo, archivo_nombre, archivo_tipo FROM ordenes_venta_pagos WHERE id=$1 AND empresa_id=$2 AND orden_id=$3`,
		id, empresa, orden).Scan(&b, &nombre, &tipo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", "", contab.ValidationError{"la evidencia no existe"}
	}
	return b, nombre, tipo, err
}

// RevisarPago accepts or rejects an evidence; a rejection needs a reason
// the customer sees.
func (s *Service) RevisarPago(ctx context.Context, empresa, usuario int, orden, id int64, aceptar bool, nota string) error {
	nota = strings.TrimSpace(nota)
	estado := "aceptado"
	if !aceptar {
		estado = "rechazado"
		if nota == "" {
			return contab.ValidationError{"indique el motivo del rechazo"}
		}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE ordenes_venta_pagos SET estado=$5, nota=$6, revisado_por=$4, revisado=now()
		WHERE id=$1 AND empresa_id=$2 AND orden_id=$3`, id, empresa, orden, nullUsuario(usuario), estado, nota)
	if err == nil && tag.RowsAffected() == 0 {
		return contab.ValidationError{"la evidencia no existe"}
	}
	return err
}
