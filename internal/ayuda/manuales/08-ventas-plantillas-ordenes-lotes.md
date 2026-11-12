# Copias, plantillas, órdenes de venta y envío por lotes

Herramientas para emitir más rápido: copiar comprobantes, reutilizar plantillas, registrar órdenes de venta que se canjean después, y firmar comprobantes para enviarlos a SUNAT por lotes.

## Copiar un comprobante

En la vista de cualquier comprobante pulse **Copiar**. contabb guarda un **borrador nuevo** con los mismos datos (cliente, ítems, moneda, observaciones y demás) y lo abre para modificarlo.

- La copia lleva la **fecha de hoy** y no tiene número.
- No copia el **vencimiento**, las **cuotas** de crédito ni las **guías**, que pertenecen a la venta original.
- Si la copia ya no es válida (por ejemplo, la serie se desactivó), se abre el formulario con el motivo para corregirla.

## Plantillas de venta

Una plantilla es un **detalle de ítems con nombre**, sin tipo de comprobante, que se reutiliza al emitir. Útil para servicios recurrentes, paquetes de productos o conceptos que se facturan siempre igual.

### Crear una plantilla

- En **Facturación → Plantillas de venta → Nueva plantilla**: nombre, observaciones opcionales e ítems.
- O desde un comprobante con **Guardar como plantilla**: toma sus ítems y observaciones y la nombra con el cliente y el número (si el nombre ya existe, agrega «(2)»).

El nombre es único por empresa y los ítems se validan como en un comprobante, incluida la cuenta de ventas.

### Usar una plantilla

- En **Nuevo comprobante electrónico**, elija la plantilla en **Plantilla de venta** y pulse **Cargar ítems**: reemplaza los ítems sin tocar el cliente ni los demás datos, y llena las observaciones si estaban vacías.
- O desde la lista de plantillas con **Usar**, que abre un comprobante nuevo con esos ítems.

Las plantillas también se cargan en las órdenes de venta.

## Órdenes de venta

Una orden de venta es un **recibo interno**: no se envía a SUNAT ni genera asiento. Se usa para registrar una venta y emitir después el comprobante de pago, por ejemplo al consolidar varios pedidos de un cliente.

> El comprobante de pago debe emitirse al entregar el bien o al cobrar, lo que ocurra primero. La orden de venta no lo reemplaza.

### Registrar una orden

En **Facturación → Órdenes de venta → Nueva orden**: fecha, cliente (con consulta de RUC o DNI), moneda, porcentaje de IGV, ítems (o una plantilla) y observaciones. Cada orden toma el número siguiente de la empresa: OV-000001, OV-000002…

Si la empresa tiene vendedores, elija el **vendedor** de la orden: pasa al comprobante al canjearla y cuenta para su comisión. Si el cliente tiene una **línea de crédito**, la orden se revisa contra ella (ver el manual **Ventas y CRM**).

Si la empresa tiene **listas de precios**, elija una en **Lista de precios** antes de escribir los productos: toman el valor de la lista en lugar del catálogo.

Con **Imprimir** se obtiene el recibo interno con la leyenda «Documento interno: no es un comprobante de pago».

### Estados de una orden

| Estado | Significado |
| --- | --- |
| pendiente | Nada facturado; se puede modificar, anular o canjear |
| en canje | Uno de sus comprobantes está en borrador: emítalo o elimínelo para seguir |
| parcial | Facturada en parte; el resto sigue por facturar |
| canjeada | Todo facturado |
| cerrada | Facturada en parte; el saldo ya no se facturará |
| anulada | Ya no se facturará |

Aparte se muestra la **entrega** por guías de remisión: en blanco (sin guías), **entrega parcial** o **entregada**.

Una orden solo se modifica o anula mientras no tenga nada facturado ni entregado. Una orden facturada en parte se **cierra** con **Cerrar saldo**, y se puede **reabrir**.

### Canjear órdenes por un comprobante

1. En **Órdenes de venta**, marque una o varias órdenes **pendientes** del mismo cliente y moneda (o use **Canjear por comprobante** desde una orden).
2. Indique la **fecha de emisión** y pulse **Canjear las marcadas por un comprobante**.
3. contabb crea un **borrador** de factura (si el cliente tiene RUC) o de boleta, en la primera serie activa de ese tipo, con los ítems de todas las órdenes y la referencia «ÓRDENES DE VENTA OV-…» en las observaciones.
4. Revise el borrador y emítalo. Las órdenes quedan **canjeadas**.

El canje toma lo que **falta facturar** de cada orden. Si la orden es en dólares, el comprobante toma el **tipo de cambio de venta** de su fecha (o el último anterior) registrado en **Contabilidad → Tipo de cambio**.

Si elimina el borrador, o el comprobante se anula o SUNAT lo rechaza, sus cantidades vuelven a quedar por facturar. La vista del comprobante muestra las órdenes que canjea.

### Facturar en parte

Para facturar solo una parte de una orden, por ejemplo lo que se entrega o se cobra ahora:

1. Abra la orden y despliegue **Facturar en parte**.
2. Indique cuánto de cada ítem se factura ahora y la fecha de emisión.
3. Pulse **Crear el comprobante**: queda en borrador con esas cantidades. El descuento, el ISC y el impuesto a las bolsas de cada ítem se prorratean.

La orden muestra en cada ítem lo **facturado** y lo **entregado**. **Facturar el saldo** factura todo lo que falta. Las órdenes con **descuento global** u **otros cargos** se facturan completas.

### Entregar en partes con guía de remisión

**Entregar con guía** abre una guía de remisión con el cliente, su dirección, los comprobantes ya emitidos de la orden y las cantidades **por entregar**. Bájelas para entregar solo una parte. contabb no deja entregar más de lo pedido.

Cuando la orden se entrega con guías, el **stock lo descargan las guías**: sus facturas no lo vuelven a descargar. Al facturar, el comprobante cita las guías emitidas de la orden que aún no cita otro comprobante.

### Enlace para el cliente y evidencias de pago

**Crear enlace para el cliente** genera una dirección que puede enviar al cliente por correo o WhatsApp. Sin ingresar a contabb, el cliente ve:

- la orden, con lo entregado;
- sus comprobantes emitidos;
- los pagos que reportó.

Desde ahí **sube la constancia de su pago** (imagen o PDF de hasta 5 MB) con la fecha, el importe, el medio y el número de operación.

Las órdenes con evidencias por revisar se marcan en la lista. En la orden, abra el archivo y **acéptelo** o **recházelo** con el motivo, que el cliente verá.

Aceptar una evidencia no registra el cobro. Emita el comprobante (el pago obliga a emitirlo) y registre la cobranza en **Ventas y CRM → Cobranzas**.

**Desactivar** el enlace impide abrirlo; si lo vuelve a compartir, se crea uno nuevo.

## Firmar sin enviar y envío por lotes

Solo con el canal **SUNAT directo**. SUNAT da un plazo de **3 días calendario** después de la fecha de emisión para enviar cada comprobante; contabb permite firmarlo de inmediato y enviarlo después, en lote.

### Firmar sin enviar

En un borrador pulse **Firmar sin enviar**, o en el formulario **Guardar y firmar sin enviar**. contabb numera el comprobante, genera y firma el XML y guarda el hash: queda en estado **firmado**.

- Ya se puede **imprimir** (con su QR) y **enviar por correo** al cliente.
- No se puede modificar, anular ni eliminar (salvo los del ambiente de pruebas).
- Su vista indica hasta qué día debe enviarse.
- El **asiento de provisión** se genera cuando SUNAT lo recibe.

### Pendientes de envío

En **Facturación → Pendientes de envío** se listan los firmados agrupados por **día de emisión**, con la fecha límite y el aviso «quedan N días», «último día» o «plazo vencido».

1. Use la casilla de cada día para marcar o desmarcar todos sus comprobantes (vienen todos marcados).
2. Pulse **Enviar los marcados**.
3. contabb los envía uno por uno, en orden de emisión y **tal como se firmaron**, e informa cuántos se enviaron, aceptaron y rechazaron.

Un comprobante que no se pudo enviar (por ejemplo, por una falla de conexión) sigue firmado y en la lista, con el motivo del último intento. También se puede enviar uno solo con **Enviar a SUNAT** desde su vista.

Si SUNAT rechaza un comprobante ya entregado al cliente, corríjalo con una nota de crédito o emita uno nuevo, según el caso.
