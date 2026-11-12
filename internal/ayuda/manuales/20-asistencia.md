# Control de asistencia

El menú **Asistencia** lleva el registro de control de asistencia que exige el D.S. 004-2006-TR: la hora de entrada y de salida de cada trabajador. Cada día se calcula a partir de:

- el **horario** del trabajador;
- sus **marcaciones**;
- los **feriados**;
- las **solicitudes** aprobadas (vacaciones, descansos, licencias y permisos).

Al cerrar el mes, la asistencia **pasa al cuadro de horas** de la planilla: faltas, vacaciones, descansos, licencias, tardanzas, horas extra aprobadas y feriados trabajados.

## Permisos

- **asistencia**: horarios, marcaciones, correcciones, solicitudes, importación y configuración.
- **asistencia_aprobar**: aprobar o rechazar solicitudes y horas extra.
- **asistencia_quiosco**: solo marcar en el quiosco. Es para el usuario del equipo que queda en el local.

Pasar la asistencia al cuadro de horas requiere el permiso de **planilla**.

## Puesta en marcha

1. En **Asistencia → Horarios** cree los horarios: la entrada y la salida de cada día de la semana y el refrigerio. Los días sin turno son de descanso. Asígnelos a los trabajadores al guardar el horario, o en la asistencia de cada uno.
2. En la asistencia de cada trabajador, fije su **PIN de marcación** (4 a 8 dígitos) y entrégueselo. Lo usa en el quiosco y en el portal, y puede cambiarlo en el portal.
3. En **Asistencia → Configuración** indique:
   - la **tolerancia** de tardanza;
   - si los trabajadores marcan desde el **celular**;
   - si se exige estar en el local (con sus coordenadas y el radio permitido);
   - si se exige una **foto** al marcar.

Asigne los horarios al **inicio del mes**: el horario se aplica a todos los días del mes, y los días ya pasados sin marcaciones salen como faltas. Si empieza a mitad de mes, importe las marcaciones anteriores del reloj o regístrelas a mano.

## Cómo marcan los trabajadores

| Medio | Cómo |
| --- | --- |
| **Celular** | En el **portal del trabajador** (la dirección figura en la configuración, terminada en /t), con su documento y PIN. Un botón marca la entrada o la salida según la última del día. Si la empresa lo exige, toma la ubicación y la foto |
| **Quiosco** | Un equipo en el local con un usuario que tiene el permiso de quiosco: el trabajador escribe su documento y PIN |
| **Reloj de marcación** | **Asistencia → Importar del reloj**: líneas `documento;AAAA-MM-DD HH:MM;tipo` (el tipo es opcional). Las ya importadas se omiten |
| **A mano** | En la asistencia del trabajador, con el motivo |

Para proteger las cuentas:

- Después de cinco PIN errados, el acceso del trabajador se bloquea 15 minutos.
- La misma marcación dentro de dos minutos se rechaza.

## El registro no se altera

Una marcación **no se modifica ni se borra**. Si está mal, se **anula** con el motivo y se registra la correcta a mano, también con su motivo.

El registro conserva la marcación anulada, quién la anuló y por qué. La propia base de datos lo garantiza.

## Asistencia del día y del trabajador

**Asistencia → Asistencia del día** muestra, para una fecha, el horario, la entrada y la salida de cada trabajador, sus minutos de tardanza, el tiempo trabajado y el estado. Durante el día, quien aún no marca figura como «sin marcar aún».

La asistencia de cada trabajador muestra el mes día por día: es el **registro de control de asistencia**, que se puede imprimir para una inspección de SUNAFIL. Debajo están sus marcaciones, con el origen, la distancia al local y la foto.

## Cómo se calcula cada día

| Estado | Cuándo |
| --- | --- |
| Asistió | Marcó dentro de la tolerancia |
| Tardanza | Entró después de la tolerancia: cuentan todos los minutos desde la hora de entrada |
| Marcación incompleta | Falta la entrada o la salida |
| Falta | Un día laborable sin marcaciones ni solicitud aprobada |
| Descanso o feriado | Día sin turno, o feriado |
| Descanso o feriado trabajado | Marcó en un día de descanso o feriado: pasa al cuadro de horas como feriado trabajado |
| Vacaciones, descanso médico, licencias | Hay una solicitud aprobada que cubre el día (días calendario) |

Un **permiso por horas** aprobado no cuenta la tardanza del día.

## Solicitudes

Los trabajadores las envían desde el portal, con su sustento (por ejemplo, el certificado médico), y siguen su estado. También se pueden registrar en **Asistencia → Solicitudes**. Los tipos son:

- vacaciones;
- descanso médico;
- maternidad;
- licencia con goce;
- licencia sin goce;
- permiso por horas;
- **olvidé marcar**.

Quien tiene el permiso de aprobar las revisa y, si las rechaza, indica el motivo. Al aprobar una marcación olvidada, contabb la registra a mano citando la solicitud.

## Horas extra

El tiempo trabajado después de la salida del turno solo se paga si se **aprueba**: las horas extra deben ser acordadas.

En **Asistencia → Horas extra**, para cada día, apruebe los minutos trabajados de más, o menos, o 0 para no reconocerlos. Las dos primeras horas de cada día pasan al 25 % y las siguientes al 35 %.

## Pasar al cuadro de horas

**Asistencia → Resumen del mes** muestra, por trabajador:

- los días laborables;
- las asistencias, faltas y tardanzas;
- las vacaciones, descansos y licencias;
- los feriados trabajados;
- las horas extra aprobadas;
- lo que falta revisar.

**Pasar al cuadro de horas** escribe esos datos en el cuadro de horas de la planilla. Los montos que ya tenía (bonificación, movilidad, adelantos) se conservan. Los trabajadores sin horario no se tocan.

El descanso médico va a cargo del empleador hasta los 20 primeros días del año. Los siguientes pasan como incapacidad subsidiada por EsSalud.

Revise el cuadro de horas antes de calcular la planilla. Si la planilla del mes ya está contabilizada, el cuadro no cambia.
