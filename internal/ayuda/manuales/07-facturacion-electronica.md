# Facturación electrónica

Configurar la facturación, emitir facturas, boletas y notas, consultarlas, anularlas y enviarlas por correo.

## Configuración

En **Facturación → Configuración** (permiso de configurar facturación):

### Canal de envío

- **NUBEFACT (OSE)**: el operador firma y envía a SUNAT. Requiere la **ruta** y el **token** de su cuenta de NUBEFACT.
- **SUNAT directo**: contabb genera el XML UBL 2.1, lo firma con el certificado de la empresa y lo envía a SUNAT. Requiere el **usuario secundario SOL**, su **clave**, el **certificado digital (.pfx)** y su clave, y los **datos del emisor** (nombre comercial, ubigeo, dirección fiscal, urbanización, distrito, provincia, departamento y código de establecimiento).

El **ambiente** puede ser **pruebas (beta)** o **producción**. Los comprobantes enviados al ambiente de pruebas no tienen valor ante SUNAT y se pueden eliminar junto con su asiento.

### Otros datos

- **Formato del PDF** (A4, A5 o ticket).
- **Cuenta de detracciones** del Banco de la Nación, para las operaciones sujetas a detracción.
- **Correo saliente** (servidor SMTP, puerto, usuario, clave y remitente) para enviar los comprobantes a los clientes. Si no se configura, se usa la cuenta del servidor, si existe.
- **Asiento de provisión**: subdiario y cuentas por cobrar en soles y en dólares, IGV, ventas por defecto, ISC, ICBPER, otros cargos, anticipos y percepciones.
- **Series**: por tipo de comprobante. Las de factura empiezan con F, las de boleta con B; solo las series activas se usan al emitir.

Las credenciales se guardan cifradas.

### Series

Agregue en **Configuración** una serie por tipo de documento:

| Documento | La serie empieza con |
| --- | --- |
| Facturas y sus notas | F |
| Boletas y sus notas | B |
| Guías de remisión remitente | T |
| Comprobantes de retención | R |

En contingencia, la serie empieza con un dígito.

### Tasa del IGV

Los comprobantes salen con el **18 %** (IGV más el Impuesto de Promoción Municipal) salvo que la empresa tenga una tasa especial, como la de
las micro y pequeñas empresas de restaurantes, hoteles y alojamientos turísticos. En ese caso, en **Configuración → Tasa del IGV** registre un
**tramo**: desde, hasta (vacío mientras siga vigente), el porcentaje y la base legal. Verifique con su contador la tasa y los requisitos
vigentes antes de registrarla.

- La tasa es la de la **fecha de emisión**. El punto de venta, las órdenes de venta, las cotizaciones, los alquileres y el hotel la toman
  solos; en un comprobante manual el campo **IGV %** viene con la tasa del día y se puede cambiar.
- Las **órdenes de venta** y los **folios del hotel** se recalculan con la tasa del día en que se facturan, no la del día en que se
  registraron.
- Las **notas de crédito y débito** llevan siempre la tasa del comprobante que modifican, aunque se emitan con otra tasa vigente.
- Un tramo con comprobantes emitidos no cambia de porcentaje ni se elimina, y sus fechas no pueden dejar fuera esos comprobantes: ciérrelo
  con una fecha final y cree otro. Tampoco se crea un tramo sobre fechas con comprobantes emitidos a otra tasa.

**Productos con la tasa general.** La tasa especial se aplica por actividad principal. Un producto ajeno a ella (por ejemplo, la venta de
recuerdos en un hotel MYPE) se marca en el catálogo como **«Siempre con la tasa general del IGV (18 %)»**. SUNAT exige **una sola tasa
por comprobante**: un comprobante con líneas a dos tasas se rechaza (validaciones 3068 y 3462, comprobado en su ambiente beta). Por eso el
punto de venta, las órdenes y el check-out del hotel toman la tasa de los productos del comprobante (la general si todos sus gravados son
de tasa general; la de la empresa si no) y rechazan la mezcla: esos productos se venden en un comprobante aparte. SUNAT acepta hoy la tasa
de 18 % y la de 10.5 %.

El catálogo y las listas de precios guardan el **valor sin IGV**, así que al cambiar la tasa cambia el precio con IGV. Para conservar los
precios que ve el cliente, use **Recalcular los valores del catálogo**: indique la tasa anterior y la nueva, revise la lista de cambios
(valor actual y nuevo, precio con IGV antes y después) y confirme. Se ajustan los productos gravados en soles del catálogo y de las listas,
salvo los de tasa general.
Los precios del hotel ya están con IGV y no cambian.

El registro de ventas toma los importes de cada comprobante. En un comprobante contable registrado a mano, la base se deduce del IGV al 18 %:
si tiene otra tasa, corrija el registro.

## Productos y servicios

En **Facturación → Productos y servicios** se registra el catálogo: código, descripción, unidad, valor unitario sin IGV, tipo de IGV, código de SUNAT y cuenta de ventas. Al escribir el código en un comprobante, sus datos se completan solos. El mismo catálogo sirve para las compras, con categorías, listas de precios e importación desde Excel: vea el manual **Catálogo, compras y proveedores**.

## Emitir un comprobante

1. Vaya a **Facturación → Nuevo comprobante electrónico**.
2. Elija el tipo (**factura**, **boleta**, **nota de crédito** o **nota de débito**) y la **serie**.
3. Revise la **fecha de emisión**, el **vencimiento**, el **tipo de operación**, la **moneda** y el **porcentaje de IGV**.
4. Complete el **cliente**: tipo y número de documento (con RUC o DNI se traen el nombre y la dirección), dirección y correo. Marque **Enviárselo por correo** si corresponde.
5. Registre los **ítems**: producto, descripción, unidad, cantidad, valor unitario sin IGV, descuento, tipo de IGV, ISC, ICBPER, anticipo y cuenta de ventas. Los totales se calculan mientras escribe.
6. Si es al **crédito**, registre las **cuotas** con su fecha e importe. Si corresponde, indique **detracción**, **percepción** o **retención**, las **guías** relacionadas y los datos adicionales.
7. Pulse **Guardar y emitir**, o **Guardar borrador** para emitirlo después.

### Casos tributarios soportados

Operaciones gravadas, exoneradas, inafectas, de exportación y gratuitas; IVAP; ISC; ICBPER (bolsas); descuentos por ítem y globales; anticipos y su regularización; detracción, percepción y retención; crédito en cuotas; ventas a no domiciliados y otros tipos de operación de SUNAT.

### Notas de crédito y débito

Desde un comprobante aceptado, use **Nota de crédito** o **Nota de débito**: el formulario se abre con los datos del documento que modifica. Elija el **tipo de nota** (anulación de la operación, descuento, devolución, corrección, intereses por mora, etc.) y ajuste los ítems. La nota lleva la tasa del IGV del comprobante que modifica.

## Después de emitir

En **Facturación → Comprobantes electrónicos** se listan los comprobantes del periodo con su estado:

| Estado | Significado |
| --- | --- |
| borrador | Guardado, sin enviar; se puede modificar o eliminar |
| firmado | Envío directo: numerado y firmado, falta enviarlo a SUNAT |
| pendiente | Recibido por el OSE, SUNAT aún no responde |
| aceptado | Válido ante SUNAT |
| rechazado | SUNAT lo rechazó; corrija y emita otro |
| baja_pendiente | Anulación enviada, SUNAT la procesa |
| anulado | Dado de baja ante SUNAT |

Desde el comprobante puede:

- **Consultar estado** ante SUNAT o el OSE.
- Descargar el **PDF**, el **XML** y el **CDR**, o ver la **representación impresa** con su código QR (envío directo).
- **Enviar por correo** a uno o varios destinatarios (separados por comas).
- **Generar o actualizar el asiento** de provisión si no se generó al emitir.

## Asiento de provisión

Cuando SUNAT acepta (o el OSE recibe) el comprobante, contabb genera el asiento de provisión en el subdiario configurado: cuentas por cobrar contra ventas e IGV. Ese asiento alimenta el registro de ventas y el PLE. Si falta alguna cuenta en la configuración, contabb lo avisa y el asiento se puede generar después desde el comprobante.

**Anticipos por el envío directo a SUNAT.** El comprobante que deduce anticipos se envía también por el envío directo: su valor de venta
incluye la base de los anticipos, el importe con impuestos incluye su total, y el monto a pagar es ese total menos los anticipos
(comprobado en el ambiente beta de SUNAT, en facturas y boletas).

**Comprobante pagado con anticipos.** Si los anticipos deducidos cubren todo el comprobante, su total es cero: el asiento no lleva cuenta por cobrar y el comprobante igual va al registro de ventas.

**Exportación de hospedaje a no domiciliados.** El tipo de operación 0202 (hospedaje a un no domiciliado) lleva en cada línea los datos del huésped que pide SUNAT (catálogo 55). contabb lo emite desde el módulo de hoteles y solo por el envío directo a SUNAT; con NUBEFACT aún no está disponible.

**Anticipos.** Un ítem cuya cuenta de ventas es la **cuenta de anticipos** de la configuración factura un anticipo: el asiento la abona con el cliente como anexo y el número del comprobante. Un ítem de **regularización de anticipo** (que cita la serie y el número del comprobante de anticipo) la carga con el mismo cliente y ese número, así que cada anticipo queda en cero al deducirse. Sin cuenta de anticipos configurada, la regularización se carga a la cuenta de ventas por defecto.

## Anular un comprobante

Desde un comprobante aceptado, **Anular** pide el motivo (hasta 100 caracteres) y envía la comunicación de baja (facturas) o el resumen diario (boletas). La baja queda **pendiente** hasta que SUNAT responde; consulte su estado desde el comprobante. Requiere el permiso de anular.

## Envío programado

Un borrador se puede **programar** para una fecha y hora: se numera y se envía en ese momento, como si se hubiera pulsado Emitir. La hora debe estar dentro del plazo de SUNAT (hasta 3 días después de la emisión). Un envío programado se puede cancelar.
