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
| pendiente | Por canjear; se puede modificar, anular o canjear |
| en canje | Su comprobante está en borrador |
| canjeada | Su comprobante ya se emitió |
| anulada | Ya no se canjeará |

### Canjear órdenes por un comprobante

1. En **Órdenes de venta**, marque una o varias órdenes **pendientes** del mismo cliente y moneda (o use **Canjear por comprobante** desde una orden).
2. Indique la **fecha de emisión** y pulse **Canjear las marcadas por un comprobante**.
3. contabb crea un **borrador** de factura (si el cliente tiene RUC) o de boleta, en la primera serie activa de ese tipo, con los ítems de todas las órdenes y la referencia «ÓRDENES DE VENTA OV-…» en las observaciones.
4. Revise el borrador y emítalo. Las órdenes quedan **canjeadas**.

Si elimina el borrador, o el comprobante se anula o SUNAT lo rechaza, las órdenes vuelven a quedar **pendientes**. La vista del comprobante muestra las órdenes que canjea.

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
