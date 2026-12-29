# contabb

Sistema contable web: partida doble, libros legales y registros de compras y ventas para Perú.

**Stack:** Go 1.27 · PostgreSQL 16 · HTML renderizado en el servidor con un poco de JavaScript.
Todo se compila en un solo ejecutable con las plantillas y los estilos incluidos.

## Qué incluye

- Licencias: varios clientes comparten la base y cada uno ve solo sus datos (seguridad por filas de PostgreSQL). Se ingresa con licencia + usuario + clave, o solo usuario y clave en el subdominio propio de la licencia
- Usuarios por licencia con claves bcrypt: administrador de la licencia, o usuario con empresas y acciones asignadas
- Plan de cuentas básico, intermedio (PCGE hasta 5 dígitos, 1765 cuentas) o completo (2439 cuentas) al crear la empresa, importable en CSV, JSON o Excel (también plantillas de plan de cuentas de otros sistemas) y exportable, con reglas por cuenta: anexo obligatorio, centro de costo, control por documento, fecha de vencimiento y cuentas automáticas (destino 9x/79, variación 20/61)
- Anexos con validación de RUC, búsqueda del nombre, la dirección y el ubigeo en SUNAT (RUC) o RENIEC (DNI) y registro desde el mismo comprobante cuando el anexo no existe; tablas generales (subdiarios, monedas, documentos, centros de costo…), tipo de cambio diario traído de SUNAT
- Comprobantes bimoneda (MN / US$) con numeración por subdiario y mes, validación debe = haber, ajuste de redondeo, anulación y cierre de periodos
- Libro diario, libro mayor y balance de comprobación con la hoja de trabajo del PCGE (inventario, naturaleza, función)
- Tasa del IGV por empresa y periodo (por ejemplo, la tasa especial de las MYPE de restaurantes y hoteles): la toma cada comprobante según
  su fecha de emisión, las notas la del comprobante que modifican, y una herramienta recalcula el catálogo para conservar los precios.
- Facturación electrónica (Perú): factura, boleta, notas de crédito y débito con todos los casos de la API de
  NUBEFACT (gravado, exonerado, inafecto, exportación, gratuitas, IVAP, ISC, ICBPER, descuentos, anticipos,
  detracción, percepción, retención, crédito en cuotas, guías); envío por el OSE NUBEFACT, consulta y anulación;
  asiento de provisión automático que alimenta el registro de ventas y el PLE (si no se generó al emitir, se genera o
  actualiza después desde el comprobante); envío programado a una fecha y hora (dentro del plazo de SUNAT); los
  comprobantes emitidos en el ambiente de pruebas se pueden eliminar con su asiento; catálogo de productos y series;
  copia de un comprobante a un borrador nuevo y plantillas de venta (ítems con nombre que se cargan al emitir, creadas
  a mano o desde un comprobante); órdenes de venta (recibos internos numerados, sin envío a SUNAT ni asiento) que se
  canjean, una o varias del mismo cliente, por una factura o boleta en borrador y vuelven a quedar por canjear si el
  comprobante se elimina, se anula o se rechaza; con el envío directo a SUNAT, un comprobante puede firmarse sin
  enviarse (numerado, con XML y hash, listo para imprimir) y enviarse después, por lotes de días, desde «Pendientes de
  envío», que muestra el plazo de SUNAT de cada día.
  Las credenciales se guardan cifradas con `CONTABB_CLAVE_MAESTRA`.
- Envío directo a SUNAT (sin OSE): XML UBL 2.1 firmado con el certificado de la empresa, envío al billService con el
  usuario secundario SOL, CDR, XML y hash guardados, representación impresa con QR. Probado contra SUNAT beta
  (`CONTABB_SUNAT_BETA=1 go test ./internal/localization/pe/see/ ./internal/facturacion/`). Pendiente: bajas y
  resumen diario, y la regularización de anticipos (que por ahora se emite por NUBEFACT).
- Envío del comprobante por correo al cliente (al ser aceptado, si se marcó, o a mano desde el comprobante): representación
  impresa, XML firmado y CDR adjuntos (con NUBEFACT, sus enlaces). Cuenta SMTP propia de cada empresa, cifrada, o la del
  servidor (`CONTABB_SMTP_SERVIDOR`, `CONTABB_SMTP_PUERTO`, `CONTABB_SMTP_USUARIO`, `CONTABB_SMTP_CLAVE`,
  `CONTABB_SMTP_REMITENTE`); siempre por TLS.
- Guías de remisión electrónicas remitente (tipo 09): destinatario, motivo de traslado, partida y llegada con ubigeo,
  transporte público (transportista) o privado (vehículo y conductor, o vehículo M1/L), bienes y documentos
  relacionados; se generan también desde una factura o boleta emitida. Salen por NUBEFACT o directo a la API REST de
  SUNAT (XML DespatchAdvice firmado, ticket y CDR con el enlace del QR) con las credenciales de la API y el usuario
  secundario SOL; en pruebas usan el servidor de pruebas de NUBEFACT. La anulación se hace en SUNAT Operaciones en
  Línea y se registra en contabb. Las rutas de la API de guías siguen el manual de SUNAT y aún no se probaron con
  credenciales reales.
- Activos fijos (Perú): registro de tangibles (33), propiedades de inversión (31) e intangibles (34) por categoría con sus
  cuentas (activo, 39x, 68x), serie, marca, modelo, ubicación y centro de costo. Cada activo lleva dos libros: NIIF (vida
  útil en meses, valor residual) y tributario (tasa anual con el tope del art. 22 RLIR / art. 39 LIR; intangibles al 100 %
  en un ejercicio o lineal hasta en 10 años, sin amortización si su vida es indefinida). La depreciación se calcula mes a
  mes con 4 decimales, nunca supera el costo menos el residual (el último cargo toma el remanente) y genera el asiento
  68 contra 39; un mes se puede recalcular mientras sea el último. Bajas por venta o castigo con su asiento (39 y 655
  contra la cuenta del activo). Reportes de movimiento por periodo, cuadro de movimiento (roll-forward) y diferencias
  NIIF-tributarias (NIC 12), exportables a Excel (CSV), y el PLE 7.1 anual. Retiros parciales: una fracción del costo y de
  la depreciación sale y el resto sigue depreciándose.
- Activos inmobiliarios por unidad: inmueble → nivel → unidad (sección exclusiva, bien común o zona reservada) con
  numeración actual y anterior, partida registral, áreas en m² (inicial, ampliaciones, retiros y ventas) y alícuota. El
  terreno, la edificación y los equipos de cada unidad son activos del registro enlazados a ella. La venta de una unidad se
  revisa antes de registrarse y genera un asiento que retira sus componentes y, si se elige, la parte de cada bien común
  según su alícuota sobre las de las unidades aún en propiedad (la última unidad se lleva el saldo). Reclasificación entre
  existencias (20/21), inversión (31) y uso propio (33) por transferencia, sin cortar la depreciación. Matriz por nivel y
  sección (áreas, valor histórico y depreciación con columnas separadas para el cargo del ejercicio y el retiro por venta),
  validada en vertical y horizontal y exportable a CSV.
- Letras de cambio por cobrar y por pagar: canje de un documento (12 / 42) por un cronograma de letras (capital constante
  o cuota fija, a una tasa efectiva anual) que se revisa antes de registrarse; los intereses quedan diferidos (49 / 37) y
  pasan al ingreso o al gasto (77 / 67) con el devengo del mes en que vence cada letra. Las letras por cobrar pasan por
  cartera, cobranza libre o garantía, descuento bancario (con la obligación con el banco hasta que el aceptante paga) y
  protesto; ambas se pagan (con interés moratorio sugerido) o se renuevan con amortización e interés nuevo. Cada movimiento
  genera su asiento con el anexo, el tipo de documento, el número y el vencimiento de la letra, y el último se puede
  anular. Reportes de antigüedad (por vencer y vencidas a 30, 60, 90, 120 y más días, con las descontadas aparte),
  letras por protestar (plazo de 8 días) y cuadro de intereses diferidos. La venta de una unidad inmobiliaria y la compra
  de un activo enlazan con el canje. Solo moneda nacional.
- Centros de costo jerárquicos (la jerarquía sale del código: 1 → 101 → 10101) con destino propio a la clase 9 contra la
  79. En las cuentas marcadas con amarre por centro de costo (por defecto, gastos 62 a 66 y 68) el destino sale del centro
  de la línea o de su padre más cercano; si no hay, del amarre de la cuenta en el plan (así la 67 sigue a la 97 aunque lleve
  centro). El gasto de un activo se reparte entre varios centros por porcentaje y cada mes calculado guarda su reparto;
  el estado de gastos de depreciación lo resume por centro (con subtotales de la jerarquía), cuenta y categoría. Cada
  categoría puede tener su propia cuenta de costo neto de enajenación (655) y de castigo.
- Etiquetas analíticas de la licencia, libres y agrupadas por dimensión (Proyecto, Régimen...), asignables a activos,
  unidades inmobiliarias y letras (una por dimensión; un componente toma la de su unidad salvo que tenga la suya). Los
  reportes de activos, la matriz inmobiliaria, el estado de gastos de depreciación y las letras se filtran por etiqueta; el
  cuadro de movimiento y el estado de gastos se agrupan además por dimensión.
- Copropiedad entre empresas del grupo: el inmueble y sus unidades son de la licencia; cada unidad tiene cuotas por empresa
  (propietaria con su porcentaje, o administradora) tomadas por defecto del inmueble. Un componente que registra una
  propietaria se crea en cada copropietaria con su parte del costo, con la categoría del mismo código, así cada RUC deprecia
  y declara solo lo suyo; la administradora registra solo su equipamiento. El área es común: un retiro de área retira la
  parte de los componentes en los libros de cada copropietaria. Cada propietaria clasifica, vende y reclasifica su parte.
  Con depreciación ya registrada las cuotas solo cambian por una transferencia de cuota (retiro con asiento en la
  vendedora y activos nuevos al precio en la adquirente), que se puede anular. La matriz inmobiliaria se consolida para
  quien tiene acceso a todas las copropietarias.
- Alquileres: contratos de la licencia sobre una o más unidades, con el inquilino y conceptos mensuales que factura cada
  empresa (el alquiler una propietaria, repartible entre copropietarias según sus cuotas; el mantenimiento la
  administradora). Al ponerse en vigencia se genera el cronograma mensual por concepto (primer y último mes
  proporcionales) y se impide alquilar la misma unidad dos veces en las mismas fechas; la terminación anticipada anula las
  cuotas posteriores. Garantías (467) y adelantos de renta (122) con recepción, aplicación y devolución, contabilizados en
  la empresa titular con el inquilino como cliente. El estado comercial de cada unidad (arrendada, vacía o uso propio)
  sale de los contratos. Cada empresa factura desde el cronograma las cuotas del mes que le tocan: un comprobante
  electrónico por contrato (factura o boleta según el documento del inquilino, con los días del mes parcial), en borrador
  o emitido de inmediato; si se anula o se rechaza, sus cuotas vuelven a quedar por facturar. El cálculo de depreciación
  avisa (sin bloquear) cuando una copropietaria deprecia su cuota de una unidad sin participar en un contrato vigente.
- Catálogo y compras: un solo catálogo de bienes y servicios para vender y comprar, con categorías que dan las
  cuentas (ventas, compras, existencias, variación y costo), valor de compra, tipo de existencia (tabla 5) y código de
  detracción; importación y descarga en CSV o Excel. Los inventarios son opcionales por empresa: sin ellos todo ítem es
  de registro rápido, y con ellos solo los bienes marcados como inventariables llevarán stock. Listas de precios por
  tipo de cliente que la orden de venta aplica al elegir los productos; las órdenes de venta guardan sus líneas.
  Órdenes de compra con proveedor, entrega, condición de pago y líneas del catálogo o de texto libre, impresas o
  enviadas por correo al proveedor; con la factura del proveedor se registran como compra: asiento en el subdiario de
  compras (cada línea a su cuenta y centro de costo, IGV y cuenta por pagar con el proveedor como anexo), documento en el
  registro de compras y control de facturas duplicadas. Anular el asiento deja la orden por registrar de nuevo.
- Compras y proveedores (SRM): requerimientos internos con aprobación; cotizaciones de proveedores y cuadro
  comparativo que resalta el menor precio por línea y la mejor cotización completa, y genera la orden con la elegida.
  Aprobación de órdenes desde un monto configurable; recepción de bienes o conformidad de servicios (parcial o total,
  con guía) y cruce de tres vías al registrar la factura (lo pedido, lo recibido y el total facturado). Cuentas por
  pagar desde los asientos (42 y 43) con antigüedad de saldos; programación de pagos aprobada antes de pagarse, con
  detracción propuesta según la tabla 54 de los productos y retención del 3 % para agentes de retención; el pago genera
  su asiento y lleva la constancia de la detracción al registro de compras. Comprobantes de retención electrónicos
  (tipo 20) por proveedor desde la programación pagada, enviados directo a SUNAT, con su reversión. Evaluación de
  proveedores (calidad, plazo, precio y servicio) con su puntualidad de entrega.
- Inventarios (opcionales por empresa, solo de los bienes marcados como inventariables): almacenes, kardex valorizado
  por promedio ponderado o PEPS calculado de las recepciones de órdenes de compra, las guías de venta, los comprobantes
  vendidos sin guía, las notas de crédito por devolución y los movimientos a mano (tabla 12); transferencias, lotes con
  vencimiento (las salidas sin lote toman los que vencen primero), stock mínimo, tomas de inventario con ajuste de
  sobrantes y faltantes, costeo mensual contabilizado (costo de ventas 69/20, devoluciones, faltantes, sobrantes y
  otras salidas), números de serie por unidad (entran con la recepción, salen con la factura o la guía, vuelven con la
  nota de crédito) y libros electrónicos 12.1 y 13.1.
- Ventas y CRM: prospectos que se convierten en oportunidades, embudo de ventas en tablero (prospección, calificación,
  propuesta, negociación, ganada o perdida) con monto ponderado por probabilidad, actividades agendadas (llamadas,
  reuniones, correos, visitas y tareas), cotizaciones de venta con validez que se convierten en órdenes de venta,
  vendedores con comisión sobre el valor de venta y meta mensual, líneas de crédito por cliente revisadas al generar
  cada orden (deuda más órdenes por facturar), cuentas por cobrar desde los asientos (12 y 13) con antigüedad de
  saldos y estado de cuenta, gestiones de cobranza con compromisos de pago, y recibos de cobranza contabilizados con
  la retención del IGV y la detracción del cliente. Órdenes de venta facturadas y entregadas en partes (guías por lo
  que falta entregar), con un enlace para que el cliente vea su orden y suba la evidencia de su pago.
- Cumplimientos: matriz de obligaciones de cada área (normas legales, contratos, mantenimientos y procedimientos
  internos) con norma, autoridad, multa en UIT y riesgo; recurrencias en fechas fijas, desde la última ejecución o al
  vencer un documento, que abren órdenes con checklist y evidencias; aprobación por otra persona con su clave, sello
  SHA-256 y órdenes cerradas que la base de datos no deja modificar; semáforo, calendario y avisos por correo. Se
  enlaza con el ERP: orden de compra al contratista con la conformidad del servicio al cerrar, enlace para que el
  contratista registre su trabajo, plazo de atención medido por proveedor, asistencia de los trabajadores del área e
  historial en las fichas de activos, unidades inmobiliarias, trabajadores y proveedores. Hallazgos con causa raíz,
  acciones correctivas y verificación de eficacia; plantillas de obligaciones de Perú; cronograma tributario de SUNAT
  por último dígito del RUC, cargado desde la consola; e indicadores de cumplimiento, exposición a multas y contratistas.
- Control de asistencia: horarios por día de la semana, marcaciones de entrada y salida desde el celular del
  trabajador (portal con documento y PIN, ubicación y foto opcionales), un quiosco en el local o el reloj de marcación;
  el registro de control que exige el D.S. 004-2006-TR, donde una marcación solo se anula con su motivo; tardanzas,
  faltas, feriados, solicitudes de vacaciones, descansos, licencias y permisos con aprobación, horas extra aprobadas al
  25 % y 35 %, y el paso del mes al cuadro de horas de la planilla.
- Tesorería: extractos bancarios importados (CSV o texto pegado, con cargo y abono o importe con signo) que se cruzan
  solos con las líneas de la cuenta de bancos por importe, fecha y número de operación; cruce manual, asiento de los
  cargos y abonos del banco ya conciliado, y el estado de conciliación bancaria; flujo de caja proyectado a 13 semanas
  o 6 meses desde las cuentas por cobrar y por pagar y las partidas esperadas, y el flujo real de los últimos meses.
- Punto de venta (Perú): cajas con sus series y lista de precios, turnos con fondo, ingresos y retiros de efectivo y
  arqueo al cierre; venta con lector de código de barras, boleta o factura emitida al momento en formato ticket, pago
  en efectivo con vuelto, tarjeta, Yape / Plin o transferencia, combinables; el inventario y el asiento salen del
  comprobante, y al cerrar los pagos se registran como recibos de cobranza por medio de pago. Almacén por caja, por área
  o por producto (y por línea con permiso), código de barras, áreas de venta (cocina, bar, mostrador) con su centro de
  costo en el asiento, control de stock al vender, diferencia de arqueo contabilizada, desglose del turno por documento,
  almacén y área, y reporte de ventas por área. Cuentas en espera que se recuperan y cobran después (o pasan al siguiente
  turno), pantalla en cuadrícula por categoría para pantallas táctiles, lista de precios elegida al vender, atajos de
  teclado y ticket de 80 o 58 mm con QR para impresoras térmicas. Notas de venta (órdenes de venta que llevan la cuenta del
  cliente, descuentan el stock y se canjean después, en lote al cierre o desde órdenes de venta; cobradas antes del canje
  van a anticipos y se aplican al comprobante) y venta al crédito con la línea de crédito del CRM. Restaurante: plano de mesas,
  pedidos para llevar y delivery (con recargo), rondas con notas que se envían a cocina como comandas por área (impresas o en
  la pantalla de cocina), anulación con motivo, mover y unir mesas, precuenta y cuenta dividida por productos o en partes
  iguales; perfil de mozo que toma pedidos sin cobrar. Descargo de insumos por receta al cerrar el turno (platos no
  inventariables con receta, por almacén del área, con merma), idempotente y recalculable.
- Hotel (Perú), primera etapa: tipos de habitación con su capacidad y tarifa base, habitaciones con bloqueos por fechas,
  tarifas por temporada y día de la semana con estancia mínima (cada noche toma la más específica), reservas de una o varias
  habitaciones con precio sugerido, asignación de habitación al reservar o después, sin sobreventa salvo permiso, tentativas que
  vencen si no se confirman, y calendario de habitaciones con la disponibilidad por tipo. Recepción: check-in con el registro de
  huéspedes (documento, nacionalidad, residencia, tarjeta andina), estadías con o sin reserva, cuenta de la habitación con
  folios A y B donde cada cargo es una orden de venta del cliente, anulación con motivo, y cierre del día que carga cada noche
  una sola vez y marca las reservas que no se presentaron. Adelantos de reservas y estadías cobrados en la caja de la recepción
  con su boleta o factura de anticipo (en el hospedaje el IGV nace al cobrar), deducidos en el comprobante del check-out;
  cancelación con penalidad (comprobante que deduce los adelantos) y devolución con nota de crédito. Exportación de hospedaje
  a no domiciliados (operación 0202 con los datos del huésped, por el envío directo a SUNAT). Check-out: carga las noches pendientes, factura cada folio en un solo comprobante con sus
  órdenes de venta y el cliente que se indique, aplica los adelantos y cobra el saldo por medio de pago o al crédito de la empresa.
  Cargo a habitación desde las cajas del punto de venta que lo ofrecen (orden de venta del folio, sin cobro, con vale de cargo
  para la firma del huésped) y tablero de limpieza con camarera y nota; el check-in solo acepta habitaciones limpias.
  Reportes: ocupación por día y tipo con ADR y RevPAR sin IGV, ingresos por concepto y área, registro de huéspedes y
  estadística mensual con los capítulos II a V del formulario T-1 de MINCETUR (capacidad, alojamiento utilizado y tarifa por
  clase de habitación, arribos por día, residencia y motivo del viaje), imprimibles y en CSV.
- Producción (Perú): recetas con materiales por lote, merma, mano de obra y costos indirectos, y su costo estándar;
  órdenes de producción que, al terminarse, sacan los materiales a su costo promedio (operación 10) e ingresan el
  producto terminado a su costo real (operación 19), con lote y vencimiento; recálculo del costo y anulación; el
  costeo mensual contabiliza el consumo y la producción terminada.
- Presupuestos por cuenta, centro de costo y mes, con versiones en borrador y una aprobada por año; se crean en
  blanco, desde lo contabilizado de un año o copiando otro, con un ajuste porcentual, y se importan de CSV; la
  ejecución presupuestal compara con lo contabilizado por periodo y centro de costo (con sus hijos) y marca los
  excesos y los gastos sin presupuesto.
- Trabajadores (Perú): ficha de cada trabajador con los datos que pide el T-Registro
  (identificación, domicilio, régimen laboral, tipo de trabajador, ocupación de la tabla 30, contrato, jornada,
  remuneración, régimen pensionario con CUSPP y comisión de la AFP, régimen de salud, EPS y SCTR), validada contra las
  tablas paramétricas de SUNAT y la legislación vigente (no menos de la RMV en jornada completa, SIS solo en
  microempresa, CUSPP en el SPP). Las cuentas de sueldo y CTS se guardan cifradas. Cada trabajador tiene su anexo de
  tipo T para la 41. Los cambios de tipo de trabajador, salud, pensión o SCTR abren periodos con fecha; el cese cierra
  los periodos con su motivo (tabla 17) y se puede anular mientras no se informe. Derechohabientes con el documento que
  acredita el vínculo. Archivos de carga masiva del T-Registro (RP_RUC.ide, .tra, .per, .est, .cta y RD_..._ALTA/BAJA)
  con solo las novedades por informar, que se marcan como informadas cuando SUNAT las acepta. Configuración por
  empresa: régimen laboral, establecimiento, subdiario y mapa de cuentas del PCGE (62, 40, 41, 14 y 16). Permisos
  `planilla_ver` (ver remuneraciones) y `planilla`.
- Planillas: cuadro de horas mensual (faltas, vacaciones, descansos médicos, subsidios, licencias, sobretiempo, tardanzas,
  bonificaciones, movilidad, adelantos); planilla mensual con básico por días, asignación familiar, horas extra,
  remuneración vacacional, feriados trabajados, ONP o AFP (aporte, prima con tope y sin prima desde los 65 años, comisión), renta de quinta
  categoría por el procedimiento del art. 40 del reglamento, EsSalud con base mínima y SCTR, seguro Vida Ley y SENATI con las
  tasas de la empresa; gratificaciones de julio y diciembre
  con la bonificación extraordinaria de la Ley 30334; CTS de mayo y noviembre con 1/6 de la gratificación (ambas con el
  promedio de las remuneraciones variables regulares); liquidación de
  beneficios al cese (CTS, gratificación y vacaciones truncas, vacaciones pendientes, indemnización por despido); récord
  vacacional. Cada cálculo usa los valores legales vigentes en su periodo. Al contabilizar la planilla se generan su asiento
  (gasto por centro de costo del trabajador, tributos, neto por anexo) y el de las provisiones del mes (NIC 19), que la
  vacación, la gratificación, la CTS y la liquidación aplican, llevando la diferencia al gasto; anular deja recalcular.
  Boletas de pago imprimibles y por correo (D.S. 009-2011-TR), archivo de abono de haberes y de CTS, archivos de importación
  del PLAME (.jor, .snl, .rem) y de AFPnet (texto de ancho fijo), reportes de provisiones, récord vacacional, contratos por
  vencer y retenciones de quinta, y certificados de trabajo y de retenciones. Trabajadores y cuadro de horas se importan desde
  CSV o Excel (.xlsx), con plantilla, códigos de SUNAT y revisión de todas las filas antes de guardar.
- Legislación laboral común a todas las empresas del país: tablas paramétricas de la Planilla Electrónica de SUNAT,
  valores con fecha de vigencia (UIT, RMV, EsSalud, ONP, asignación familiar, sobretiempo, bonificación extraordinaria,
  deducciones de quinta), tasas de las AFP por mes de devengue con la remuneración máxima asegurable, regímenes con sus
  beneficios (gratificación, CTS, vacaciones, asignación familiar, indemnización, utilidades), tramos de quinta categoría
  y feriados. Se consulta en «Legislación laboral», con el historial de vigencias de los valores y de las tasas de las AFP, y
  solo se modifica desde la consola de la plataforma, que guarda en una bitácora cada alta, cambio o eliminación con quién
  la hizo, cuándo y los valores antes y después.
- Consultas con IA: preguntas en lenguaje natural que Gemini (Agent Platform / Vertex AI) convierte en SQL; contabb lo
  ejecuta en solo lectura con el rol `contabb_ia` (sin usuarios ni credenciales), limitado a la licencia y a las empresas
  del usuario, con tiempo máximo y bitácora. El plan Enterprise agrega un resumen ejecutivo ("CFO virtual").
  Se activa con `CONTABB_IA_PROYECTO` (y opcionalmente `CONTABB_IA_REGION`, `CONTABB_IA_MODELO`, `CONTABB_IA_CREDENCIALES`
  con la clave de una cuenta de servicio) o con `CONTABB_IA_CLAVE` (Gemini API).
- Sitio público en la raíz del dominio principal (en el subdominio de una licencia, la raíz lleva al ingreso) y, dentro
  del sistema, «Ayuda y manuales»: manuales en Markdown incluidos en el ejecutable (`internal/ayuda/manuales`) y un
  asistente RAG que busca las secciones más cercanas a la pregunta (BM25 sobre el texto en español) y hace que Gemini
  responda solo con ellas, citándolas; sin IA configurada muestra las secciones encontradas.
- «Solicitar una demostración» en el sitio: guarda la solicitud y, si está configurado, envía al visitante los datos de
  la licencia demo y avisa al dueño.
- Consola de la plataforma (`/plataforma`, solo en el dominio principal) para el dueño del sistema, con usuarios y
  sesiones propios: licencias (datos comerciales, suspensión, administrador), pagos con la fecha hasta la que está
  pagada cada licencia, seguimiento de las solicitudes de demo y la cuenta de correo de la plataforma (clave cifrada
  en la base) con el texto del correo de la demo, y la legislación laboral. Trabaja con el rol dueño de la base; el rol de la web no ve sus tablas.
- Registro de compras y registro de ventas:
  - el documento se genera solo al grabar comprobantes de subdiarios de compras o ventas, y se puede corregir a mano;
  - exporta a Excel (CSV);
  - genera libros electrónicos PLE 8.1, 8.2 (vacío) y 14.1;
  - compara contra la propuesta del SIRE (RCE / RVIE), subida como archivo o descargada directamente por la API del SIRE;
  - valida en SUNAT (consulta integrada de comprobantes) los documentos del mes y marca los anulados o inexistentes.
  Ambas usan las credenciales de la API de SUNAT de la empresa (client ID y secret, cifrados) y, para el SIRE, el
  usuario secundario SOL. Las rutas de la API del SIRE siguen el manual de SUNAT y aún no se probaron con credenciales reales.

## Países

El núcleo contable no conoce las leyes de ningún país. Cada empresa tiene un país (`PE` por defecto) y su
localización (`internal/localization/<país>`) define la identificación fiscal, la hoja de trabajo del
balance, las cuentas que generan el registro de compras y ventas, la tasa del impuesto y las tablas y el
plan con que nace la empresa. Para agregar un país se implementa `localization.Pais` y se registra en `init`.

## Uso diario

```powershell
.\scripts\db-iniciar.ps1          # solo después de reiniciar Windows
.\bin\contabb.exe servir           # abre http://127.0.0.1:8090
```

## Comandos

| Comando | Qué hace |
| --- | --- |
| `contabb servir` | Inicia el servidor web en `CONTABB_ADDR` |
| `contabb licencia -codigo L -nombre "..." [-subdominio S -plan enterprise]` | Crea o modifica una licencia (código y subdominio: hasta 8 letras minúsculas o números) |
| `contabb usuario -licencia L -alias X [-admin]` | Crea un usuario de la licencia o cambia su clave (la pide por teclado) |
| `contabb empresa -licencia L -codigo 0001 -nombre "..." [-ruc R]` | Crea una empresa con subdiarios, monedas, tipos de documento y un plan de cuentas básico |
| `contabb plataforma -correo C [-nombre N]` | Crea un usuario de la consola de la plataforma o cambia su clave (mínimo 12 caracteres, la pide por teclado) |
| `contabb migrar` | Aplica el esquema de base de datos (también se hace al arrancar) |

La configuración se lee de `.env` o del entorno: `CONTABB_DATABASE_URL` (rol dueño: migraciones y
comandos), `CONTABB_APP_DATABASE_URL` (rol `contabb_app` de la web, sin privilegios de dueño; obligatorio salvo
`CONTABB_SIN_RLS=1` en desarrollo), `CONTABB_DOMINIO` (dominio principal, para los subdominios), `CONTABB_ADDR` y
`CONTABB_HTTPS=1` (cookies seguras cuando el sitio se sirve por HTTPS), `CONTABB_CLAVE_MAESTRA`
(`openssl rand -base64 32`; cifra las credenciales de facturación: guárdela, sin ella hay que reingresarlas) y `CONTABB_DECOLECTA_TOKEN`
(token de [Decolecta](https://decolecta.gitbook.io/docs) para buscar RUC en SUNAT y DNI en RENIEC, y
traer el tipo de cambio SUNAT; sin él esas funciones no aparecen).

## Servidor

`deploy/desplegar.sh <dominio>` compila contabb para Linux y lo instala en la VM de GCP con
`gcloud`: PostgreSQL local, servicio `contabb` de systemd en `127.0.0.1:8090` y un sitio de
nginx con certificado de Let's Encrypt. La primera vez crea la base y `/etc/contabb/contabb.env`;
las siguientes solo reemplazan el ejecutable. Antes de cada actualización guarda un respaldo en `/var/backups/contabb` (los 10 últimos). Para crear
el administrador de una licencia, en la VM:

```bash
sudo bash -c 'set -a; . /etc/contabb/contabb.env; cd /opt/contabb; ./contabb usuario -licencia L -alias ADMIN -admin'
```

y, para el usuario de la consola de la plataforma:

```bash
sudo bash -c 'set -a; . /etc/contabb/contabb.env; cd /opt/contabb; ./contabb plataforma -correo su@correo.com -nombre "Su nombre"'
```

### Respaldos y alertas

Con `/etc/contabb/respaldos.env` (`BUCKET=` y `PROYECTO=`), cada despliegue instala los scripts de `deploy/respaldos` en
`/opt/contabb/respaldos` con sus timers de systemd:

| Timer | Cuándo | Qué hace |
| --- | --- | --- |
| `contabb-respaldo` | Cada día, 03:30 de Perú | `pg_dump` de la base, subido a `gs://contabb-respaldos-brokods/contabb/` (us-east1, otra región que la VM); el bucket impide borrar cada copia por 30 días y la borra a los 31 |
| `contabb-prueba-restauracion` | El día 1 de cada mes | Restaura el último respaldo del bucket en una base aparte, compara migración, licencias y empresas con la base en uso y la borra |
| `contabb-estado` | Cada 6 horas | Envía a Cloud Monitoring `custom.googleapis.com/contabb/respaldos_ok` (0 si no hay respaldo en 26 horas, prueba en 35 días o el disco pasa del 85 %) |

Los scripts usan la cuenta de servicio de la VM (sin claves guardadas). Además, el disco de la VM tiene instantáneas diarias con
14 días de retención (política `instantanea-diaria-14d`), la clave maestra está en Secret Manager (`contabb-clave-maestra`) y
Cloud Monitoring avisa por correo si `contabb.com/login` deja de responder o si el estado de los respaldos falla o deja de llegar.

Para restaurar un respaldo en la VM:

```bash
gcloud storage ls gs://contabb-respaldos-brokods/contabb/          # desde un equipo con gcloud
sudo systemctl start contabb-prueba-restauracion                    # o probar el último sin tocar la base en uso
sudo -u postgres pg_restore --clean --if-exists -d contabb archivo.dump   # restauración real, con el servicio detenido
```

## Desarrollo

```powershell
go build -o bin/contabb.exe ./cmd/contabb
$env:CONTABB_TEST_DATABASE_URL = "postgres://contabb:<clave>@127.0.0.1:5434/contabb_test?sslmode=disable"
go test -p 1 ./...                # la base contabb_test se borra en cada prueba
```

```text
cmd/contabb/          punto de entrada y comandos
internal/money/      importes en centavos y tipos de cambio exactos (sin float)
internal/password/   hash de claves (bcrypt)
internal/localization/      interfaz Pais: reglas de cada país separadas del núcleo contable
internal/localization/pe/   Perú: RUC, SUNAT (PLE, SIRE), hoja de trabajo del PCGE, tablas y plan iniciales
internal/localization/pe/cpe/        comprobantes electrónicos: modelo y cálculo de totales (como NUBEFACT)
internal/localization/pe/gre/        guías de remisión remitente: modelo y validación
internal/localization/pe/nubefact/   cliente de la API JSON del OSE NUBEFACT
internal/localization/pe/see/        envío directo a SUNAT: XML UBL 2.1 (comprobantes y guías) y 2.0 (retenciones), firma XMLDSig, SOAP y CDR
internal/localization/pe/tregistro.go archivos de carga masiva del T-Registro (Anexo 3 de la Planilla Electrónica)
internal/localization/pe/plame.go    archivos de importación del PLAME y de AFPnet
internal/facturacion/        configuración, series, catálogo de productos y listas de precios, emisión y asiento de provisión
internal/compras/            requerimientos, cotizaciones, órdenes de compra, recepciones, cuentas por pagar y pagos, proveedores
internal/crm/                 prospectos, oportunidades, actividades, cotizaciones, vendedores y comisiones, crédito, cuentas por cobrar y cobranzas
internal/inventario/          almacenes, kardex, movimientos, lotes, tomas de inventario y costeo mensual
internal/series/              números de serie: su estado se calcula de los documentos que mueven el bien
internal/cumplimiento/        obligaciones, recurrencias, órdenes con checklist y evidencias, aprobación, inmutabilidad y avisos
internal/pos/                 punto de venta: cajas, turnos, ventas, arqueo y cobros
internal/produccion/          recetas y órdenes de producción con su costo
internal/hotel/               hotel: tipos de habitación, habitaciones, tarifas, reservas, calendario, estadías, adelantos, check-out, cargos del POS, limpieza y reportes
internal/presupuesto/         presupuestos por cuenta, centro de costo y mes, y su ejecución
internal/tesoreria/           extractos bancarios, conciliación, flujo de caja proyectado y real
internal/asistencia/          horarios, marcaciones, cálculo diario, solicitudes, horas extra, portal del trabajador y paso a planilla
internal/activos/            activos fijos: registro, depreciación en dos libros, bajas y retiros, inmuebles por unidad, reportes y PLE 7.1
internal/letras/             letras de cambio: canje, cronograma, cobranza, descuento, renovación, protesto, devengo y reportes
internal/etiquetas/          etiquetas analíticas por dimensión y su asignación a activos, unidades y letras
internal/alquileres/         contratos de alquiler multiempresa, cronograma, garantías y adelantos, estado comercial
internal/planilla/           trabajadores, T-Registro, legislación laboral, cálculo de planillas y beneficios, asientos, PLAME y AFPnet
internal/secreto/            cifrado AES-GCM de credenciales
internal/ia/                 consultas en lenguaje natural con Gemini y resumen ejecutivo
internal/contab/     núcleo contable: partida doble, comprobantes, libros, balance (sin reglas de país)
internal/web/        servidor HTTP, sesiones, plantillas y estáticos
```

## Licencia

contabb es software libre bajo la [GNU Affero General Public License v3.0](LICENSE) (AGPL-3.0). Puedes usarlo, modificarlo y
distribuirlo; si ofreces una versión modificada a otros por la red, debes darles el código fuente de esa versión.
