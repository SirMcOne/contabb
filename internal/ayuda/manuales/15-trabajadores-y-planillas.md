# Trabajadores y planillas

Registrar a los trabajadores, llevar el cuadro de horas, calcular la planilla mensual, la gratificación, la CTS y la liquidación, contabilizarlas y preparar el T-Registro, el PLAME y AFPnet.

## Permisos

- **planilla_ver**: ver trabajadores, remuneraciones, planillas y reportes.
- **planilla**: registrar y modificar trabajadores, calcular y contabilizar planillas y descargar las declaraciones.

Los sueldos son datos reservados: quien no tiene estos permisos no ve el menú **Trabajadores**, y las consultas con IA no acceden a ellos.

## Legislación laboral

En **Trabajadores → Legislación laboral** se consultan los valores vigentes a una fecha: UIT, remuneración mínima, tasas de EsSalud y ONP, tasas de cada AFP con su remuneración máxima asegurable, regímenes laborales con sus beneficios, tramos de quinta categoría y feriados. Las secciones desplegables muestran el historial de vigencias.

Estos valores son comunes a todas las empresas y los actualiza el administrador de la plataforma. Cada cálculo usa el valor vigente en su periodo: la planilla de junio usa la remuneración mínima de junio aunque luego haya subido.

## Configuración

En **Trabajadores → Configuración** se indican el **régimen laboral** de la empresa, la **periodicidad** de la planilla, el **establecimiento** (código en el RUC; 0000 es el domicilio fiscal), el **subdiario** de los asientos y el **mapa de cuentas**:

- gastos: remuneraciones (6211), gratificaciones (6214), vacaciones (6215), EsSalud (6271), CTS (6291) e indemnizaciones (6231);
- por pagar al trabajador: remuneraciones (4111), gratificaciones (4114), vacaciones (4115) y CTS (4151), por anexo;
- tributos y aportes: EsSalud (4031), ONP (4032), AFP (407) y renta de quinta (40173);
- adelantos (141), otros descuentos (469) y subsidios por cobrar a EsSalud (168), solo si se usan;
- SCTR (6273 contra 403102 o la aseguradora), seguro Vida Ley (6274 contra 469) y SENATI (6277 contra 4033), si corresponden.

En **Seguros y contribuciones del empleador** se registran las tasas de las pólizas de **SCTR salud**, **SCTR pensión** y **seguro Vida Ley** (las fija cada aseguradora según la actividad) y si la empresa **aporta al SENATI** (actividad industrial, 0,75 %). El SCTR se calcula solo para los trabajadores que lo tienen en su ficha; el Vida Ley y el SENATI, para todos.

El plan inicial no trae la cuenta **407**: créela antes de contabilizar si tiene afiliados a una AFP. Si las cuentas de gasto exigen centro de costo, registre el **centro de costo** en la ficha de cada trabajador.

## Ficha del trabajador

En **Trabajadores → Nuevo trabajador** se registran los datos que pide el T-Registro: identificación (con búsqueda del DNI en RENIEC), domicilio con ubigeo, régimen laboral, tipo de trabajador, ocupación (tabla 30 de SUNAT), contrato, jornada, remuneración, régimen pensionario (CUSPP y tipo de comisión de la AFP), salud, EPS, SCTR y cuentas de sueldo y CTS (se guardan cifradas).

Cada dato se valida contra las tablas de SUNAT y la ley: la remuneración de una jornada completa no puede ser menor a la mínima, el SIS solo corresponde a la microempresa y la AFP exige el CUSPP.

Si el trabajador ingresó antes de usar contabb, indique en **Vacaciones gozadas antes de contabb** los días que ya tomó, para que el récord vacacional sea correcto.

Al guardar se crea su **anexo de tipo T**, que se usa en la 41 y en la 14.

## Importar trabajadores

En **Trabajadores → Importar desde CSV o Excel**:

1. Descargue la **plantilla**, ábrala en Excel y borre la fila de ejemplo.
2. Llene una fila por trabajador con los códigos de SUNAT (la página muestra los más usados). Las columnas vacías toman lo mismo que el formulario de un trabajador nuevo; las fechas van como dd/mm/aaaa y los sí/no como S o N.
3. Guárdela como CSV o como libro de Excel (.xlsx) y súbala.

Se revisan todas las filas antes de guardar: si alguna tiene errores no se importa ninguna y se indica qué corregir en cada fila. Los trabajadores ya registrados no se modifican. Escriba documentos, cuentas y CUSPP con formato de celda «Texto», para que Excel no les quite los ceros iniciales ni los pase a notación científica (contabb repone los ceros del DNI).

## Cuadro de horas

En **Trabajadores → Cuadro de horas**, por mes y por trabajador, se registran:

- días de **faltas**, **vacaciones**, **descanso médico** (los primeros 20 días, que paga el empleador), **incapacidad** y **maternidad** (subsidiados por EsSalud, sin remuneración), **licencia sin goce** y **con goce**;
- **feriados trabajados** (o días de descanso) sin descanso sustitutorio, **horas extra** al 25 % y al 35 %, y **minutos de tardanza**;
- montos del mes: **bonificación** (remunerativa), **movilidad** supeditada a la asistencia (no remunerativa), **subsidio** pagado por cuenta de EsSalud, **adelanto** y **otros descuentos**.

Lo que no se registra se entiende como mes completo trabajado.

Si la empresa lleva el **control de asistencia**, **Asistencia → Resumen del mes → Pasar al cuadro de horas** lo llena con las faltas, vacaciones, descansos, licencias, tardanzas, horas extra aprobadas y feriados trabajados (ver el manual **Control de asistencia**).

Para cargarlo desde un reloj de marcación o una hoja de cálculo, **Descargar en CSV** baja el cuadro del mes con un trabajador por fila; llénelo y súbalo con **Importar**. Cada fila reemplaza lo registrado del trabajador (por número de documento) y los que no están en el archivo no cambian. Si una fila tiene errores, no se importa nada.

## Planilla mensual

En **Trabajadores → Planillas y beneficios**, elija **Planilla de remuneraciones**, el mes y **Calcular**. Por cada trabajador:

- remuneración básica por los días pagados (mes de 30 días; el mes de ingreso o cese cuenta sus días), asignación familiar (10 % de la remuneración mínima), horas extra sobre el valor hora de la remuneración más la asignación, remuneración vacacional, bonificación, movilidad y subsidio;
- descuentos: tardanzas, ONP (13 %) o AFP (aporte, prima de seguro hasta la remuneración máxima asegurable y comisión; sin prima desde los 65 años), renta de quinta categoría, adelantos y otros descuentos;
- el feriado trabajado sin descanso sustitutorio paga la remuneración del día dos veces más (D.Leg. 713);
- aportes del empleador: EsSalud (9 %, sobre la remuneración mínima como base mínima en un mes completo; sin EsSalud con SIS), SCTR, seguro Vida Ley y SENATI con las tasas de la configuración.

La **quinta categoría** sigue el artículo 40 del reglamento: proyecta la renta del año (lo pagado, el mes, la remuneración de los meses que faltan y las gratificaciones por pagar), resta 7 UIT, aplica la escala y retiene en el mes la parte que corresponde (1/12 de enero a marzo, luego 1/9, 1/8, 1/5, 1/4 y la regularización en diciembre).

Si una AFP no tiene tasas vigentes en el mes, el cálculo se detiene y avisa: pida al administrador de la plataforma que las registre.

## Contabilizar

En el proceso, **Contabilizar** genera dos asientos:

- la **planilla**: gasto de remuneraciones y EsSalud al debe; ONP, AFP, quinta, adelantos y neto por pagar (por trabajador) al haber;
- las **provisiones del mes**: gratificación (con su bonificación extraordinaria), CTS y vacaciones de cada trabajador, gasto contra la 41.

La remuneración vacacional usa primero lo provisionado para vacaciones. **Anular asiento** deja el proceso listo para recalcular; no se puede anular un mes cuyas provisiones ya usó un proceso posterior.

## Gratificación

En julio y diciembre, elija **Gratificación** y el mes. Corresponde una remuneración (media en la pequeña empresa; nada en la microempresa) por los meses completos del semestre, menos 1/180 por cada falta, más la **bonificación extraordinaria** de la Ley 30334 (9 %, o 6,75 % con EPS). Si el trabajador cobró horas extra, feriados trabajados o bonificaciones en al menos 3 meses del semestre, su promedio entra en la remuneración computable. No lleva ONP, AFP ni EsSalud.

Al contabilizarla se aplica la provisión del semestre y la diferencia va al gasto.

## CTS

En mayo y noviembre, elija **Depósito de CTS**. Se calcula sobre la remuneración más la asignación familiar y 1/6 de la gratificación del semestre, más el promedio de las remuneraciones variables cobradas en al menos 3 meses del periodo, por los meses y días del periodo (noviembre a abril, o mayo a octubre), menos las faltas: 30 días por año en el régimen general y 15 en la pequeña empresa.

El **archivo de abono** del proceso trae la cuenta CTS de cada trabajador para el depósito.

## Cese y liquidación

En la ficha, **Registrar el cese** con el último día y el motivo. Luego **Calcular la liquidación de beneficios**:

- CTS trunca desde el inicio del periodo en curso;
- gratificación trunca por los meses completos del semestre, con su bonificación;
- vacaciones pendientes (días ganados no gozados) y truncas (desde el último aniversario);
- indemnización por despido arbitrario si el motivo es despido: los días por año de su régimen, con su tope.

Las vacaciones llevan ONP o AFP y EsSalud. La remuneración de los días trabajados del último mes va en la planilla de ese mes.

## Boletas de pago

En cada proceso, **Ver e imprimir boletas** muestra la boleta de cada trabajador para imprimir o guardar en PDF. Con el proceso contabilizado, **Enviar boletas por correo** las manda a cada trabajador desde la cuenta de correo de la empresa (la de facturación), como permite el D.S. 009-2011-TR.

## PLAME y AFPnet

En **Trabajadores → PLAME y AFPnet**, por mes:

- **PLAME**: un zip con los archivos de importación de jornada (.jor), días no laborados (.snl) e ingresos, tributos y descuentos (.rem). En el PDT PLAME use **Importar** con cada uno. EsSalud y la ONP las calcula el propio PDT.
- **AFPnet**: el archivo de texto de la planilla de aportes, una línea por afiliado con su remuneración asegurable. Se sube en AFPnet → Aportes → Presentación y pago de planillas.

## T-Registro

En **Trabajadores → T-Registro** se descargan las altas, cambios y bajas pendientes en los archivos de carga masiva. Valídelos con el PVS T-Registro, suba el zip en SOL y, cuando SUNAT los acepte, márquelos como informados.

## Reportes y certificados

En **Trabajadores → Reportes**:

- **Provisiones por trabajador**: lo provisionado y aún no pagado, que debe coincidir con la 41.
- **Récord vacacional**: días ganados, gozados y pendientes, y el valor de los pendientes.
- **Contratos por vencer** en los próximos 30 días.
- **Retenciones de quinta**: rentas y retenciones del año, con el certificado de cada trabajador.

En la ficha del trabajador están el **certificado de trabajo** y el **certificado de retenciones de quinta categoría**.
