package planilla

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"contabb/internal/contab"
)

// Derechohabiente is a dependant of a worker (structure 13).
type Derechohabiente struct {
	ID                                     int64
	TrabajadorID                           int64
	TipoDoc, NumeroDoc, PaisEmisor         string
	FechaNac                               time.Time
	ApPaterno, ApMaterno, Nombres, Sexo    string
	Vinculo, DocVinculoTipo, DocVinculoNum string
	MesConcepcion                          string // mmaaaa
	Alta, Baja                             time.Time
	MotivoBaja                             string
	Informado                              bool
	bajaInformada                          bool
}

func (d Derechohabiente) NombreCompleto() string {
	return strings.TrimSpace(strings.TrimSpace(d.ApPaterno+" "+d.ApMaterno) + ", " + d.Nombres)
}

const (
	vinculoGestante  = "04"
	vinculoHijoMenor = "05"
)

// Documents of table 27 that prove each bond (its notes).
var acreditaPorVinculo = map[string][]string{
	"02": {"05", "06", "07"},
	"03": {"08", "09", "11"},
	"04": {"01", "02", "03"},
	"05": {"10"},
	"06": {"04"},
}

func (s *Service) Derechohabientes(ctx context.Context, empresa int, trabajador int64) ([]Derechohabiente, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, trabajador_id, tipo_doc, numero_doc, pais_emisor, fecha_nac, ap_paterno, ap_materno, nombres,
			sexo, vinculo, doc_vinculo_tipo, doc_vinculo_numero, mes_concepcion, alta, baja, motivo_baja, informado, baja_informada
		FROM trabajador_derechohabientes WHERE empresa_id=$1 AND ($2 = 0 OR trabajador_id=$2) ORDER BY trabajador_id, alta, id`, empresa, trabajador)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Derechohabiente, error) {
		var d Derechohabiente
		var baja *time.Time
		err := r.Scan(&d.ID, &d.TrabajadorID, &d.TipoDoc, &d.NumeroDoc, &d.PaisEmisor, &d.FechaNac, &d.ApPaterno, &d.ApMaterno, &d.Nombres,
			&d.Sexo, &d.Vinculo, &d.DocVinculoTipo, &d.DocVinculoNum, &d.MesConcepcion, &d.Alta, &baja, &d.MotivoBaja, &d.Informado, &d.bajaInformada)
		if baja != nil {
			d.Baja = *baja
		}
		return d, err
	})
}

// AgregarDerechohabiente registers a dependant; the documents proving
// spouses, partners, expectant mothers and disabled adult children are
// required, and a child's document when it is not a DNI.
func (s *Service) AgregarDerechohabiente(ctx context.Context, empresa int, pais string, d Derechohabiente) error {
	limpiar(&d.TipoDoc, &d.NumeroDoc, &d.PaisEmisor, &d.ApPaterno, &d.ApMaterno, &d.Nombres, &d.DocVinculoNum)
	t, err := s.Trabajador(ctx, empresa, d.TrabajadorID)
	if err != nil {
		return err
	}
	var errs contab.ValidationError
	add := func(m string) { errs = append(errs, m) }
	if !t.Activo() {
		add("el trabajador ya cesó")
	}
	switch {
	case d.TipoDoc != "01" && d.TipoDoc != "04" && d.TipoDoc != "07":
		add("el derechohabiente se identifica con DNI, carné de extranjería o pasaporte")
	case d.TipoDoc == "01" && !reDNI.MatchString(d.NumeroDoc):
		add("el DNI tiene 8 dígitos")
	case d.TipoDoc != "01" && !reDocExt.MatchString(d.NumeroDoc):
		add("el número de documento tiene de 4 a 15 letras o dígitos")
	}
	if d.TipoDoc == "07" {
		if _, ok, err := s.Opcion(ctx, pais, TablaPaisEmisor, d.PaisEmisor); err != nil {
			return err
		} else if !ok {
			add("indique el país que emitió el pasaporte")
		}
	} else {
		d.PaisEmisor = ""
	}
	if d.Nombres == "" || d.ApPaterno == "" && d.ApMaterno == "" {
		add("indique los nombres y al menos un apellido")
	}
	if d.Sexo != "1" && d.Sexo != "2" {
		add("indique el sexo")
	}
	if d.FechaNac.IsZero() || d.FechaNac.After(hoy()) {
		add("indique la fecha de nacimiento")
	}
	if _, ok, err := s.Opcion(ctx, pais, TablaVinculoFamiliar, d.Vinculo); err != nil {
		return err
	} else if !ok {
		add("elija el vínculo familiar")
	}
	docs := acreditaPorVinculo[d.Vinculo]
	exigido := d.Vinculo != vinculoHijoMenor || d.TipoDoc != "01"
	switch {
	case d.DocVinculoTipo == "" && !exigido:
		d.DocVinculoNum = ""
	case !slices.Contains(docs, d.DocVinculoTipo):
		add("elija el documento que acredita el vínculo")
	case d.DocVinculoNum == "" || len(d.DocVinculoNum) > 20:
		add("indique el número del documento que acredita el vínculo (hasta 20 caracteres)")
	}
	if d.Vinculo == vinculoGestante {
		if m, err := time.Parse("012006", d.MesConcepcion); err != nil || m.After(hoy()) {
			add("indique el mes de concepción (mmaaaa)")
		}
	} else {
		d.MesConcepcion = ""
	}
	if d.Alta.IsZero() {
		d.Alta = hoy()
	}
	if len(errs) > 0 {
		return errs
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO trabajador_derechohabientes (empresa_id, trabajador_id, tipo_doc, numero_doc, pais_emisor, fecha_nac,
			ap_paterno, ap_materno, nombres, sexo, vinculo, doc_vinculo_tipo, doc_vinculo_numero, mes_concepcion, alta)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		empresa, d.TrabajadorID, d.TipoDoc, d.NumeroDoc, d.PaisEmisor, d.FechaNac, d.ApPaterno, d.ApMaterno, d.Nombres, d.Sexo, d.Vinculo,
		d.DocVinculoTipo, d.DocVinculoNum, d.MesConcepcion, d.Alta)
	if err != nil && strings.Contains(err.Error(), "duplicate key") {
		return contab.ValidationError{"el derechohabiente ya está registrado"}
	}
	return err
}

// BajaDerechohabiente ends a dependant's registration; a dependant not yet
// reported is simply removed.
func (s *Service) BajaDerechohabiente(ctx context.Context, empresa int, pais string, trabajador, id int64, fecha time.Time, motivo string) error {
	var informado bool
	err := s.pool.QueryRow(ctx, `SELECT informado FROM trabajador_derechohabientes WHERE empresa_id=$1 AND trabajador_id=$2 AND id=$3`,
		empresa, trabajador, id).Scan(&informado)
	if errors.Is(err, pgx.ErrNoRows) {
		return contab.ValidationError{"derechohabiente no encontrado"}
	} else if err != nil {
		return err
	}
	if !informado {
		_, err = s.pool.Exec(ctx, `DELETE FROM trabajador_derechohabientes WHERE empresa_id=$1 AND id=$2`, empresa, id)
		return err
	}
	if _, ok, err := s.Opcion(ctx, pais, TablaMotivoBajaDH, motivo); err != nil {
		return err
	} else if !ok || fecha.IsZero() {
		return contab.ValidationError{"indique la fecha y el motivo de la baja"}
	}
	_, err = s.pool.Exec(ctx, `UPDATE trabajador_derechohabientes SET baja=$3, motivo_baja=$4 WHERE empresa_id=$1 AND id=$2 AND baja IS NULL`,
		empresa, id, fecha, motivo)
	return err
}
