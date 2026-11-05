package ayuda

import (
	"context"
	"fmt"
	"strings"
)

// Modelo generates text from a prompt (ia.Modelo).
type Modelo interface {
	Generar(ctx context.Context, sistema, prompt string, json bool) (string, error)
}

// Fragmentos is how many sections are given to the model per question.
const Fragmentos = 6

const instrucciones = `Eres el asistente de ayuda de contabb, un sistema contable web peruano.
Responde en español, claro y breve, SOLO con la información de los fragmentos de los manuales que se te entregan.
Cuando la respuesta sea un procedimiento, usa pasos numerados con los nombres exactos de los menús y botones.
Cita los fragmentos que usaste con su número entre corchetes, por ejemplo [1] o [2][3].
Si los fragmentos no contienen la respuesta, dilo con franqueza, no inventes funciones ni pasos, y sugiere el manual más cercano.
No respondas sobre los datos contables del usuario (para eso existe «Consultar con IA») ni sobre temas ajenos a contabb.`

// Respuesta is the assistant's answer with the sections it was given.
type Respuesta struct {
	Texto   string // empty when no model is available: only the sections are shown
	Fuentes []Resultado
}

// Preguntar answers a question about contabb from its manuals: it
// retrieves the closest sections and, with a model, has it answer only
// from them. Without a model (or with no matching section) it returns
// the sections alone.
func (b *Biblioteca) Preguntar(ctx context.Context, m Modelo, pregunta string) (Respuesta, error) {
	pregunta = strings.TrimSpace(pregunta)
	if pregunta == "" {
		return Respuesta{}, nil
	}
	if len([]rune(pregunta)) > 500 {
		pregunta = string([]rune(pregunta)[:500])
	}
	r := Respuesta{Fuentes: b.Buscar(pregunta, Fragmentos)}
	if m == nil || len(r.Fuentes) == 0 {
		return r, nil
	}
	var p strings.Builder
	p.WriteString("Fragmentos de los manuales:\n\n")
	for i, f := range r.Fuentes {
		fmt.Fprintf(&p, "[%d] %s\n%s\n\n", i+1, f.Ruta(), f.Texto)
	}
	fmt.Fprintf(&p, "Pregunta del usuario: %s", pregunta)
	texto, err := m.Generar(ctx, instrucciones, p.String(), false)
	if err != nil {
		return r, err
	}
	r.Texto = strings.TrimSpace(texto)
	return r, nil
}
