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

Desde un comprobante aceptado, use **Nota de crédito** o **Nota de débito**: el formulario se abre con los datos del documento que modifica. Elija el **tipo de nota** (anulación de la operación, descuento, devolución, corrección, intereses por mora, etc.) y ajuste los ítems.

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

## Anular un comprobante

Desde un comprobante aceptado, **Anular** pide el motivo (hasta 100 caracteres) y envía la comunicación de baja (facturas) o el resumen diario (boletas). La baja queda **pendiente** hasta que SUNAT responde; consulte su estado desde el comprobante. Requiere el permiso de anular.

## Envío programado

Un borrador se puede **programar** para una fecha y hora: se numera y se envía en ese momento, como si se hubiera pulsado Emitir. La hora debe estar dentro del plazo de SUNAT (hasta 3 días después de la emisión). Un envío programado se puede cancelar.
