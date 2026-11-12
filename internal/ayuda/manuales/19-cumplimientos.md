# Cumplimientos

El menú **Cumplimientos** registra y controla lo que cada área de la empresa debe cumplir:

- normas legales (seguridad y salud en el trabajo, Defensa Civil, sanidad, tributos…);
- contratos;
- mantenimientos de locales, equipos y maquinaria;
- procedimientos administrativos internos.

Funciona así:

1. Cada **obligación** dice qué se debe cumplir, quién lo hace, cada cuánto y qué riesgo tiene no hacerlo.
2. contabb abre una **orden** cuando se acerca cada vencimiento.
3. La orden se ejecuta con su **checklist** y sus **evidencias**.
4. **Otra persona la aprueba** con su clave. Una vez cerrada, la orden **ya no se puede modificar ni borrar**.

## Permisos

- **cumplimiento**: ejecutar las órdenes (checklist, evidencias, datos) y abrir órdenes a mano.
- **cumplimiento_aprobar**: aprobar u observar las órdenes, cerrarlas como «no aplica» y abrir órdenes de corrección.
- **cumplimiento_config**: la matriz de obligaciones, sus documentos y la configuración.

Sin estos permisos se puede consultar todo.

## Obligaciones

En **Cumplimientos → Obligaciones → Nueva obligación** se registra la matriz:

| Sección | Datos |
| --- | --- |
| Qué se debe cumplir | Código, nombre, tipo (norma legal, contrato, mantenimiento o procedimiento interno), categoría, **norma y artículo**, **autoridad** que fiscaliza, a qué se aplica, el **activo fijo** o la **unidad inmobiliaria**, el **área** (un centro de costo) y descripción |
| Riesgo | **Impacto** y **probabilidad** de 1 a 5, y la **multa** por incumplir en UIT |
| Quién | **Responsable**, quién **aprueba** y si lo ejecuta personal propio o un **contratista**: su RUC (con consulta a SUNAT), nombre, contrato, plazo de atención y costo referencial sin IGV. También si cada orden lista a los **trabajadores** del área |
| Cuándo | **Frecuencia**, cómo se programa, **próximo vencimiento** y con cuántos días de anticipación se abre la orden |
| Cómo se ejecuta | El **checklist** (un paso por línea), si se exige **evidencia**, si se exige la **aprobación** de otra persona y a quién más avisar |

El **riesgo** es el impacto por la probabilidad y da la **prioridad** de las órdenes:

| Riesgo | Prioridad |
| --- | --- |
| 20 a 25 | crítica |
| 12 a 19 | alta |
| 6 a 11 | media |
| 1 a 5 | baja |

En la obligación también se guardan sus **documentos base**: manuales, pólizas, contratos o la norma misma.

Una obligación que ya no aplica se desmarca como **activa**. No se borra, para conservar sus órdenes.

## Frecuencia y programación

Las frecuencias son: una sola vez, diaria, semanal, mensual, trimestral, semestral, anual o cada N días. Hay tres formas de programar:

| Se programa | Cómo avanza el vencimiento | Ejemplo |
| --- | --- | --- |
| **En fechas fijas** | Cada periodo abre su orden aunque la anterior siga abierta | Declarar la PLAME cada mes |
| **Desde la última ejecución** | El próximo vencimiento se cuenta desde el día en que se cierra la orden | Fumigación cada 180 días |
| **Al vencer un documento** | Al cerrar la orden se indica el nuevo vencimiento del documento renovado | Certificado ITSE, recarga de extintores, póliza, SCTR |
| **Según el cronograma de SUNAT** | Cada mes vence en la fecha que SUNAT fija para el último dígito del RUC de la empresa | IGV-Renta (PDT 621), PLAME, libros electrónicos |

**Cada hora**, contabb abre las órdenes cuyo vencimiento, menos los días de anticipación, ya llegó. Abre una orden por cada vencimiento y nunca reabre ni sobrescribe una anterior.

Si una obligación en fechas fijas está atrasada, abre una orden por cada periodo vencido, hasta 12 a la vez.

También se puede **abrir una orden a mano** desde la obligación, con su fecha límite.

## Tablero

**Cumplimientos → Tablero** muestra las órdenes en cuatro columnas:

- **Por iniciar**;
- **En proceso**;
- **En revisión**;
- **Finalizadas** de los últimos 30 días.

Cada tarjeta muestra la prioridad, el área, el responsable, la fecha límite (en rojo si está vencida) y el avance del checklist. Se filtra por área o responsable, o con **Solo las mías**.

## Ejecutar una orden

En la orden:

1. **Marque cada paso** del checklist. Queda registrado quién lo marcó y cuándo.
2. **Suba las evidencias**: fotos del antes y el después, actas o certificados en imagen, PDF u Office, de hasta 10 MB. Desde el celular se puede tomar la foto directamente. Cada archivo guarda su **huella SHA-256**, que permite probar que no se cambió.
3. Registre los **datos**:
   - el monto ejecutado;
   - la factura del contratista o la orden de compra;
   - las notas;
   - si la obligación renueva un documento, su **nuevo vencimiento**.
4. Pulse **Enviar a revisión**. La orden no avanza si falta un paso, una evidencia exigida o el nuevo vencimiento.

Si la obligación no exige aprobación, el botón es **Finalizar** y la orden se cierra en ese momento.

## Revisión y cierre

Quien tiene el permiso **cumplimiento_aprobar**, y **no es quien envió la orden**, la revisa:

- **Aprobar y cerrar**: confirma con su clave y puede dejar una nota.
- **Observar y devolver**: indica qué se debe corregir. La orden vuelve a **en proceso** con la observación a la vista.

Cualquier orden abierta se puede cerrar como **no aplica**, con la justificación y la clave de quien la cierra.

Al cerrarse, la orden recibe un **sello SHA-256** de todo su contenido: sus datos, el checklist con quién y cuándo, y las huellas de sus evidencias.

Desde ese momento, ni contabb ni nadie con acceso a la base de datos puede modificarla ni borrarla, ni a su checklist ni a sus evidencias. La propia base de datos lo impide.

## Trabajadores

Marque **Cada orden lista a los trabajadores del área** en las obligaciones que alcanzan a personas: capacitaciones, simulacros, entrega de equipos de protección, exámenes médicos.

Al abrirse la orden, contabb incluye a los trabajadores en planilla del área de la obligación (o a todos, si no tiene área). En la orden:

- marque quién **asistió** y deje una nota (por ejemplo, «descanso médico»);
- **agregue** a un trabajador de otra área.

La asistencia se congela con la orden. La ficha de cada trabajador en **Planilla** muestra sus cumplimientos.

## Contratistas

Cuando la obligación la ejecuta un contratista, la orden tiene la sección **Contratista**.

**Orden de compra.** **Generar la orden de compra** (requiere también el permiso de compras) crea la orden de compra al contratista:

- por el costo referencial más IGV;
- con entrega en la fecha límite;
- cargada al área de la obligación;
- citando la orden de cumplimiento y el contrato.

La orden de cumplimiento muestra su estado, y la factura y el asiento cuando la compra se registra.

**Conformidad del servicio.** Al aprobarse y cerrarse la orden de cumplimiento, contabb registra la **conformidad del servicio** en esa orden de compra: una recepción por lo pendiente, con el número y el sello de la orden de cumplimiento. Así queda lista para registrar la factura con el cruce de tres vías.

Si la orden de compra aún no estaba aprobada, use después **Registrar la conformidad en la orden de compra**.

**Enlace para el contratista.** **Crear enlace para el contratista** genera una dirección para enviarle. Sin usuario de contabb, el contratista:

- ve la orden y los documentos base;
- marca los pasos del checklist;
- sube fotos y documentos;
- deja notas.

Todo lo que hace queda en el historial como **contratista**. El enlace solo permite registrar mientras la orden está por iniciar o en proceso; después es de consulta. **Desactivar** lo anula.

**Plazo de atención.** Cada orden finalizada de un contratista se mide contra su plazo de atención (de la apertura al cierre). La obligación y la ficha del proveedor en **Compras → Proveedores** muestran cuántas cumplió a tiempo, el promedio de días y sus órdenes de cumplimiento.

## Activos e inmuebles

La ficha de cada **activo fijo** y de cada **unidad inmobiliaria** muestra las órdenes de cumplimiento de sus obligaciones: su historial de mantenimientos, inspecciones y certificados.

## Corregir una orden cerrada

Si una orden cerrada tuvo un error, use **Corregir** con el motivo. Se abre una **nueva orden** vinculada a la anterior. La anterior queda como estaba y su historial anota la corrección.

## Historial

Cada orden lleva un **historial** con fecha, usuario y detalle de todo lo que pasó con ella:

- creada;
- iniciada;
- pasos marcados;
- evidencias subidas;
- enviada;
- observada;
- aprobada;
- corregida.

El historial solo crece: no se modifica ni se borra.

## Programación y semáforo

**Cumplimientos → Programación y semáforo** mide cada obligación activa por su orden abierta más próxima o, si no tiene, por su próximo vencimiento:

| Semáforo | Significa |
| --- | --- |
| vencido | La fecha ya pasó |
| por vencer | Vence dentro de los días de aviso |
| vigente | Vence después |
| sin programar | No tiene próximo vencimiento |

Debajo, el **calendario** del mes del periodo (el que se elige en la barra superior) muestra:

- las órdenes que vencen cada día (las cerradas, tachadas);
- los próximos vencimientos de las obligaciones sin orden abierta.

## Avisos por correo

En **Cumplimientos → Configuración** indique:

- los **días de aviso**: desde cuántos días antes una obligación está «por vencer»;
- los **correos** que reciben los avisos.

Cada obligación puede sumar sus propios correos.

Una vez al día, contabb envía a cada dirección un resumen de las órdenes abiertas:

- las que entran en el plazo de aviso;
- las que vencen; las vencidas se recuerdan cada semana mientras sigan abiertas.

Los correos salen de la cuenta de correo de la empresa (**Facturación → Configuración**) o, si no tiene, de la del servidor.

## Plantillas de Perú

En **Cumplimientos → Obligaciones → Plantillas de Perú** están las obligaciones típicas de una empresa peruana, con su norma, frecuencia y checklist:

| Grupo | Ejemplos |
| --- | --- |
| Seguridad y salud en el trabajo | Capacitaciones, comité de SST, exámenes médicos, IPERC, equipos de protección |
| Defensa Civil y municipal | Certificado de ITSE, extintores, luces de emergencia, pozo a tierra |
| Sanitario | Fumigación y limpieza de reservorios |
| Seguros | SCTR, Vida Ley, pólizas patrimoniales |
| Laboral | CTS, gratificaciones, AFPnet, rol de vacaciones |
| Tributario | PDT 621, PLAME, libros electrónicos, renta anual |
| Lavado de activos | Capacitación anual de los sujetos obligados |

Marque las que aplican y pulse **Agregar las marcadas**. Se agregan activas y sin responsable.

Después complete en cada una:

- el responsable;
- el área;
- la **multa**, que se deja en blanco porque depende del tamaño de la empresa y de la infracción;
- el próximo vencimiento, cuando depende de la empresa (por ejemplo, el certificado de ITSE).

La CTS y las gratificaciones ya traen su fecha legal. Las tributarias toman la suya del cronograma de SUNAT.

## Cronograma de SUNAT

El cronograma de vencimientos que SUNAT publica cada año lo carga el administrador de la plataforma, para todas las empresas. Se carga en **Cronograma de SUNAT**, una línea por fecha:

`tipo;periodo;dígitos;vencimiento`

| Campo | Valores |
| --- | --- |
| tipo | **mensuales** (IGV-Renta y PLAME) o **ple** (libros electrónicos) |
| periodo | El mes que se declara, AAAA-MM |
| dígitos | El último dígito del RUC: 0, 2-3 o 4,5 |
| vencimiento | AAAA-MM-DD |

Una obligación «según el cronograma de SUNAT» abre cada mes la orden del periodo, por ejemplo «PDT 621 · periodo 10/2026», con el vencimiento que corresponde al RUC de la empresa. Si el cronograma del año siguiente aún no se carga, queda **sin programar** hasta que se cargue.

## Hallazgos y acciones correctivas

Un **hallazgo** es algo que no está bien o que se puede mejorar. Puede encontrarse:

- en una orden de cumplimiento (**Registrar un hallazgo**);
- en una auditoría interna o externa;
- en una inspección de la autoridad;
- por un reclamo o queja.

Se registra en **Cumplimientos → Hallazgos y acciones** con su tipo, severidad, área, responsable y fecha límite. Hay tres tipos: no conformidad, observación u oportunidad de mejora. La severidad puede ser menor, mayor o crítica.

Se trata en cuatro pasos:

1. **Causa raíz**: el análisis de por qué ocurrió, con los cinco porqués o la espina de pescado. Una no conformidad no admite acciones correctivas sin su causa: la acción correctiva debe eliminarla.
2. **Acciones**, cada una con su responsable y fecha límite:
   - **corrección inmediata**: resuelve el problema de ahora;
   - **acción correctiva**: elimina la causa para que no vuelva a ocurrir;
   - **acción preventiva**: evita un problema que aún no ocurrió.
3. Cada acción se marca como **cumplida** con lo que se hizo. Se pueden subir evidencias.
4. Con todas las acciones cumplidas, el hallazgo queda **por verificar**. Alguien con el permiso de aprobar cumplimientos, **distinto del responsable**, verifica la **eficacia** con su clave:
   - **eficaz**: el hallazgo se cierra;
   - **no eficaz**: vuelve a tratamiento para planificar nuevas acciones, y la verificación fallida queda anotada.

Un hallazgo cerrado, con sus acciones y evidencias, no se modifica ni se borra. Uno registrado por error se **anula** con el motivo.

## Indicadores

**Cumplimientos → Indicadores** resume los doce meses hasta el periodo de la barra superior:

- el **porcentaje a tiempo**: órdenes finalizadas hasta su fecha límite;
- las órdenes **vencidas hoy**;
- la **exposición a multas**: la suma de las multas en UIT de las obligaciones con órdenes vencidas, en soles con la UIT vigente;
- los **hallazgos abiertos** y vencidos;
- el monto ejecutado.

Debajo trae el detalle:

- por mes;
- por área;
- por contratista: cuántas órdenes atendió dentro del plazo pactado y en cuántos días;
- los hallazgos abiertos por severidad.

## Ejemplos

| Obligación | Tipo | Frecuencia y programación |
| --- | --- | --- |
| Recarga de extintores | Norma legal | Anual, al vencer un documento (la etiqueta) |
| Inspección de luces de emergencia | Mantenimiento | Mensual, en fechas fijas, con checklist de prueba de encendido, limpieza de bornes y medición de batería |
| Capacitación de seguridad y salud en el trabajo | Norma legal (Ley 29783) | Trimestral, en fechas fijas, con la lista de asistencia como evidencia |
| Medición de pozos a tierra | Mantenimiento | Anual, desde la última ejecución, con el certificado del contratista |
| Fumigación y desinfección | Norma legal (sanitaria) | Semestral, desde la última ejecución |
| Renovación de la póliza de seguro | Contrato | Anual, al vencer un documento |
