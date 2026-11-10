package planilla

import (
	"context"
	"time"

	"contabb/internal/localization/pe"
)

// Pendiente is a worker with something to report to the T-Registro: the
// worker's data (Datos), periods and dependants not yet reported.
type Pendiente struct {
	Trabajador
	Datos            bool
	Periodos         []Periodo
	Derechohabientes []Derechohabiente
}

// PendientesTRegistro lists what the next upload must carry.
func (s *Service) PendientesTRegistro(ctx context.Context, empresa int) ([]Pendiente, error) {
	list, err := s.Trabajadores(ctx, empresa, Filtro{Estado: "todos"})
	if err != nil {
		return nil, err
	}
	dhs, err := s.Derechohabientes(ctx, empresa, 0)
	if err != nil {
		return nil, err
	}
	var out []Pendiente
	for _, t := range list {
		p := Pendiente{Trabajador: t, Datos: t.Activo() && t.PendienteTRegistro()}
		pers, err := s.Periodos(ctx, empresa, t.ID)
		if err != nil {
			return nil, err
		}
		for _, x := range pers {
			if !x.Informado {
				p.Periodos = append(p.Periodos, x)
			}
		}
		for _, d := range dhs {
			if d.TrabajadorID == t.ID && (!d.Informado && d.Baja.IsZero() || d.Informado && !d.Baja.IsZero() && !d.bajaInformada) {
				p.Derechohabientes = append(p.Derechohabientes, d)
			}
		}
		if p.Datos || len(p.Periodos) > 0 || len(p.Derechohabientes) > 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// ArchivosTRegistro builds the upload files for the pending list of an
// employer with the given RUC and workplace code.
func (s *Service) ArchivosTRegistro(ctx context.Context, ruc, establecimiento string, envio time.Time, pend []Pendiente) (map[string][]byte, error) {
	var trabs []pe.TRegTrabajador
	var dhs []pe.TRegDerechohabiente
	for _, p := range pend {
		t := p.Trabajador
		dir := pe.TRegDireccion{ViaTipo: t.ViaTipo, ViaNombre: t.ViaNombre, ViaNumero: t.ViaNumero, Departamento: t.Departamento,
			Interior: t.Interior, Manzana: t.Manzana, Lote: t.Lote, Kilometro: t.Kilometro, Block: t.Block, Etapa: t.Etapa,
			ZonaTipo: t.ZonaTipo, ZonaNombre: t.ZonaNombre, Referencia: t.Referencia, Ubigeo: t.Ubigeo}
		if p.Datos || len(p.Periodos) > 0 {
			cuenta, _, err := s.Cuentas(t)
			if err != nil {
				return nil, err
			}
			r := pe.TRegTrabajador{Alta: t.TregInformado.IsZero(), TipoDoc: t.TipoDoc, NumeroDoc: t.NumeroDoc, PaisEmisor: t.PaisEmisor,
				FechaNac: t.FechaNac, ApPaterno: t.ApPaterno, ApMaterno: t.ApMaterno, Nombres: t.Nombres, Sexo: t.Sexo,
				Nacionalidad: t.Nacionalidad, Telefono: t.Telefono, Correo: t.Correo, Direccion: dir, RegimenLaboral: t.RegimenLaboral,
				SituacionEducativa: t.SituacionEducativa, Ocupacion: t.Ocupacion, Discapacidad: t.Discapacidad, CUSPP: t.CUSPP,
				SCTRPension: t.SCTRPension, TipoContrato: t.TipoContrato, JornadaAtipica: t.JornadaAtipica, JornadaMaxima: t.JornadaMaxima,
				HorarioNocturno: t.HorarioNocturno, Sindicalizado: t.Sindicalizado, Periodicidad: t.Periodicidad,
				Remuneracion: t.Remuneracion, Cesado: !p.Datos, QuintaExonerada: t.QuintaExonerada,
				SituacionEspecial: t.SituacionEspecial, TipoPago: t.TipoPago, Categoria: t.Categoria, Convenio: t.Convenio,
				Establecimiento: establecimiento, Banco: t.Banco, Cuenta: cuenta}
			for _, x := range p.Periodos {
				valor := x.Valor
				if x.Tipo == PeriodoVinculo && x.Fin.IsZero() {
					valor = ""
				}
				r.Periodos = append(r.Periodos, pe.TRegPeriodo{Tipo: x.Tipo, Inicio: x.Inicio, Fin: x.Fin, Valor: valor, EPS: x.EPS})
			}
			trabs = append(trabs, r)
		}
		for _, d := range p.Derechohabientes {
			x := pe.TRegDerechohabiente{TitularTipoDoc: t.TipoDoc, TitularNumero: t.NumeroDoc, TipoDoc: d.TipoDoc, NumeroDoc: d.NumeroDoc,
				PaisEmisor: d.PaisEmisor, FechaNac: d.FechaNac, ApPaterno: d.ApPaterno, ApMaterno: d.ApMaterno, Nombres: d.Nombres,
				Sexo: d.Sexo, Vinculo: d.Vinculo, DocVinculoTipo: d.DocVinculoTipo, DocVinculoNum: d.DocVinculoNum,
				MesConcepcion: d.MesConcepcion, Baja: d.Baja, MotivoBaja: d.MotivoBaja}
			// RENIEC holds the address of adults with a DNI; the others live with the worker
			if d.TipoDoc != "01" || d.FechaNac.AddDate(18, 0, 0).After(envio) {
				x.Direccion = dir
			}
			dhs = append(dhs, x)
		}
	}
	return pe.TRegistroArchivos(ruc, envio, trabs, dhs), nil
}

// MarcarInformado records that an upload was accepted: workers not changed
// after hasta, and the periods and dependants that went in it.
func (s *Service) MarcarInformado(ctx context.Context, empresa int, hasta time.Time, trabajadores, periodos, dhs []int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE trabajadores SET treg_informado=$3 WHERE empresa_id=$1 AND id = ANY($2) AND modificado <= $3`,
		empresa, trabajadores, hasta); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE trabajador_periodos SET informado=true WHERE empresa_id=$1 AND id = ANY($2)`, empresa, periodos); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE trabajador_derechohabientes SET baja_informada = baja IS NOT NULL AND informado, informado=true
		WHERE empresa_id=$1 AND id = ANY($2)`, empresa, dhs); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
