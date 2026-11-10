package planilla

import (
	"bytes"
	"context"
	"encoding/csv"
	"sort"
	"time"

	"contabb/internal/localization/pe"
	"contabb/internal/money"
)

// boletasMes lists the pay slips of every run of a month but the CTS
// deposit (which is not declared as pay), by worker.
func (s *Service) boletasMes(ctx context.Context, empresa, anio, mes int) (map[int64][]Boleta, []int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM planilla_procesos WHERE empresa_id=$1 AND anio=$2 AND mes=$3 AND tipo <> 'cts'
		ORDER BY id`, empresa, anio, mes)
	if err != nil {
		return nil, nil, err
	}
	var procesos []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, nil, err
		}
		procesos = append(procesos, id)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	por := map[int64][]Boleta{}
	var orden []int64
	for _, p := range procesos {
		bs, err := s.Boletas(ctx, empresa, p, 0)
		if err != nil {
			return nil, nil, err
		}
		for _, b := range bs {
			if por[b.TrabajadorID] == nil {
				orden = append(orden, b.TrabajadorID)
			}
			por[b.TrabajadorID] = append(por[b.TrabajadorID], b)
		}
	}
	return por, orden, nil
}

// Plame builds the PLAME files of a month from its pay slips and time sheet.
func (s *Service) Plame(ctx context.Context, empresa int, ruc string, anio, mes int) (map[string][]byte, error) {
	por, orden, err := s.boletasMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	tareos, err := s.tareosMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, err
	}
	var ts []pe.PlameTrabajador
	for _, id := range orden {
		bs := por[id]
		t := bs[0].Trabajador
		td := tareos[id]
		pt := pe.PlameTrabajador{TipoDoc: t.TipoDoc, NumeroDoc: t.NumeroDoc, HorasExtra: td.Extra25 + td.Extra35,
			Suspensiones: map[string]int{"07": td.Faltas, "23": td.Vacaciones, "20": td.DescansoMedico, "21": td.Incapacidad,
				"22": td.Maternidad, "05": td.SinGoce, "26": td.ConGoce}}
		montos := map[string]money.Amount{}
		var codigos []string
		for _, b := range bs {
			pt.HorasOrdinarias += b.Horas
			for _, l := range b.Lineas {
				if _, ok := montos[l.Concepto]; !ok {
					codigos = append(codigos, l.Concepto)
				}
				montos[l.Concepto] += l.Monto
			}
		}
		sort.Strings(codigos)
		for _, c := range codigos {
			pt.Conceptos = append(pt.Conceptos, pe.PlameConcepto{Codigo: c, Devengado: montos[c], Pagado: montos[c]})
		}
		ts = append(ts, pt)
	}
	return pe.PlameArchivos(ruc, anio, mes, ts), nil
}

// AFPnet builds the month's contribution file for the private pension
// funds, from the pay subject to pension of each affiliate.
func (s *Service) AFPnet(ctx context.Context, empresa, anio, mes int) ([]byte, []string, error) {
	por, orden, err := s.boletasMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, nil, err
	}
	tareos, err := s.tareosMes(ctx, empresa, anio, mes)
	if err != nil {
		return nil, nil, err
	}
	ini, fin := time.Date(anio, time.Month(mes), 1, 0, 0, 0, 0, time.UTC), finMes(anio, mes)
	var filas []pe.AFPnetFila
	for _, id := range orden {
		t := por[id][0].Trabajador
		if !EsAFP(t.RegimenPensionario) {
			continue
		}
		var base money.Amount
		for _, b := range por[id] {
			base += b.BasePension
		}
		f := pe.AFPnetFila{CUSPP: t.CUSPP, TipoDoc: t.TipoDoc, NumeroDoc: t.NumeroDoc, ApPaterno: t.ApPaterno, ApMaterno: t.ApMaterno,
			Nombres: t.Nombres, Vigente: true, Inicia: !t.FechaIngreso.Before(ini), Cesa: !t.FechaCese.IsZero() && !t.FechaCese.After(fin),
			Remuneracion: base, AFP: t.RegimenPensionario}
		if base == 0 {
			td := tareos[id]
			switch {
			case td.SinGoce > 0:
				f.Excepcion = "L"
			case td.Incapacidad+td.Maternidad > 0:
				f.Excepcion = "U"
			default:
				f.Excepcion = "O"
			}
		}
		filas = append(filas, f)
	}
	txt, fuera := pe.AFPnet(filas)
	return txt, fuera, nil
}

// Abono is the bank transfer list of a run: each worker's net pay (or CTS)
// with the account it goes to.
func (s *Service) Abono(ctx context.Context, empresa int, proceso int64) ([]byte, error) {
	p, err := s.Proceso(ctx, empresa, proceso)
	if err != nil {
		return nil, err
	}
	bs, err := s.Boletas(ctx, empresa, proceso, 0)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("\ufeff") // UTF-8 with BOM and semicolons, as the other spreadsheet exports
	w := csv.NewWriter(&b)
	w.Comma = ';'
	w.Write([]string{"Tipo de documento", "Número de documento", "Apellidos y nombres", "Banco", "Cuenta", "Importe"})
	for _, x := range bs {
		sueldo, cts, err := s.Cuentas(x.Trabajador)
		if err != nil {
			return nil, err
		}
		banco, cuenta := x.Trabajador.Banco, sueldo
		if p.Tipo == TipoCTS {
			banco, cuenta = x.Trabajador.BancoCTS, cts
		}
		w.Write([]string{x.Trabajador.TipoDoc, x.Trabajador.NumeroDoc, x.Trabajador.NombreCompleto(), banco, cuenta, x.Neto.String()})
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// Retencion is a worker's employment income and tax withheld in a year.
type Retencion struct {
	Trabajador      Trabajador
	Renta, Retenido money.Amount
}

// RetencionesQuinta lists each worker's year for the certificate of tax
// withheld (art. 45 of the regulation).
func (s *Service) RetencionesQuinta(ctx context.Context, empresa, anio int) ([]Retencion, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.trabajador_id, sum(b.base_quinta),
			COALESCE(sum((SELECT sum(monto) FROM planilla_boleta_lineas l WHERE l.boleta_id = b.id AND l.concepto = $3)), 0)
		FROM planilla_boletas b JOIN planilla_procesos p ON p.id = b.proceso_id
		WHERE b.empresa_id=$1 AND p.anio=$2 GROUP BY b.trabajador_id`, empresa, anio, CQuinta)
	if err != nil {
		return nil, err
	}
	sumas := map[int64]Retencion{}
	for rows.Next() {
		var id int64
		var r Retencion
		if err := rows.Scan(&id, &r.Renta, &r.Retenido); err != nil {
			return nil, err
		}
		sumas[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return nil, err
	}
	var out []Retencion
	for _, t := range list {
		if r, ok := sumas[t.ID]; ok {
			r.Trabajador = t
			out = append(out, r)
		}
	}
	return out, nil
}

// FilaRecord is a worker's vacation record with the pay it represents.
type FilaRecord struct {
	Trabajador Trabajador
	Record
	Valor money.Amount // pending days at the current pay
}

// Records lists the active workers' vacation records at a date.
func (s *Service) Records(ctx context.Context, empresa int, pais string, al time.Time) ([]FilaRecord, error) {
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "activos"})
	if err != nil {
		return nil, err
	}
	regs, err := s.Regimenes(ctx, pais, true)
	if err != nil {
		return nil, err
	}
	por := map[string]Regimen{}
	for _, g := range regs {
		por[g.Codigo] = g
	}
	var out []FilaRecord
	for _, t := range list {
		gozados, err := s.VacacionesGozadas(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		rec := RecordVacacional(t, por[t.RegimenLaboral], al, gozados)
		out = append(out, FilaRecord{Trabajador: t, Record: rec, Valor: parte(t.Remuneracion, int64(rec.Pendientes), 30)})
	}
	return out, nil
}

// PorVencer lists the active workers whose fixed-term contract ends within
// dias days of al (or has already ended).
func (s *Service) PorVencer(ctx context.Context, empresa int, al time.Time, dias int) ([]Trabajador, error) {
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "activos"})
	if err != nil {
		return nil, err
	}
	var out []Trabajador
	for _, t := range list {
		if !t.ContratoFin.IsZero() && !t.ContratoFin.After(al.AddDate(0, 0, dias)) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ContratoFin.Before(out[j].ContratoFin) })
	return out, nil
}
