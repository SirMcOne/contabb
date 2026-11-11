# Catálogo, listas de precios y órdenes de compra

Un solo catálogo de productos y servicios para vender y comprar, listas de precios para las órdenes de venta, y órdenes de compra que se envían al proveedor y luego se registran como compra.

## Permisos

- **facturacion**: registrar y modificar productos, categorías y listas de precios.
- **compras**: registrar órdenes de compra, enviarlas, registrarlas como compra y configurar compras.

Sin estos permisos se puede consultar todo, pero no modificarlo.

## Catálogo de productos y servicios

En **Facturación → Productos y servicios** (o **Compras → Productos y servicios**) está el catálogo. Cada ítem tiene:

| Dato | Para qué sirve |
| --- | --- |
| Tipo | **Bien** o **Servicio** |
| Inventariable | Solo para bienes y solo si la empresa lleva inventarios (ver abajo) |
| Categoría y marca | Agrupan el catálogo; la categoría da las cuentas |
| Valor de venta | Sin IGV, con su moneda y tipo de IGV, el que proponen las órdenes y comprobantes |
| Valor de compra | Sin IGV, referencial: el que propone la orden de compra |
| Cuenta de ventas y de compras | Si se dejan en blanco, se toman de la categoría |
| Tipo de existencia | Tabla 5 de SUNAT (mercaderías, materias primas, envases…) |
| Detracción | Código de la tabla 54 si el bien o servicio está sujeto al SPOT |

### Bienes inventariables y de registro rápido

Llevar inventarios es **opcional**. Se activa en **Compras → Configuración → La empresa lleva inventarios**.

- **Sin inventarios**: todos los ítems son de **registro rápido**. Se eligen en una orden de venta, de compra o en un comprobante solo para no volver a escribir su descripción, precio y cuenta.
- **Con inventarios**: puede marcar como **inventariables** los bienes cuyo stock quiere controlar (kardex, almacenes, costo de ventas). Los servicios y los bienes que deje sin marcar siguen siendo de registro rápido.

Para desactivar los inventarios, primero desmarque los productos inventariables.

> El control de stock (almacenes, kardex y costo de ventas) llega en una próxima versión; por ahora la marca deja el catálogo preparado.

### Categorías

En **Productos y servicios → Categorías** se registran las familias del catálogo con sus cuentas:

- **ventas** (70) y **compras o gasto** (60, 63, 65…);
- y, para los inventarios, **existencias** (20, 24, 25), **variación de existencias** (61) y **costo de ventas** (69).

Un producto sin cuenta propia toma la de su categoría y, si tampoco la tiene, la de la configuración de facturación o de compras. Una categoría con productos no se puede eliminar: desactívela o cambie sus productos de categoría.

### Importar el catálogo

En **Productos y servicios → Importar desde CSV o Excel**:

1. Descargue la **plantilla** (o **Descargar en CSV** para corregir el catálogo actual) y ábrala en Excel.
2. Llene una fila por ítem; solo el código y la descripción son obligatorios. Los sí/no van como S o N, y los valores aceptan coma o punto decimal.
3. Guárdela como CSV o como libro de Excel (.xlsx) y súbala.

Se revisan todas las filas antes de guardar: si alguna tiene errores no se importa ninguna y se indica qué corregir. Los códigos que ya existen se **actualizan** con los datos del archivo.

## Listas de precios

En **Productos y servicios → Listas de precios** se crean listas como «Mayoristas» o «Distribuidores», cada una con su moneda, y en cada lista el valor sin IGV de los productos que lo cambian.

En la **orden de venta**, elija la lista en **Lista de precios**: los productos que se escriban después toman el valor de la lista; los que no están en ella conservan el del catálogo. La orden recuerda con qué lista se preparó.

## Órdenes de compra

Una orden de compra es el **pedido al proveedor**: no genera asiento. Cuando llega la factura del proveedor, se **registra** como compra.

### Configuración

En **Compras → Configuración**:

- el **subdiario** del registro de compras, para que el documento entre al libro y al PLE;
- las cuentas **por pagar** en soles y en dólares (42), la del **IGV** (40) y la **cuenta de compras por defecto**;
- la **condición de pago** que proponen las órdenes nuevas.

### Registrar una orden

En **Compras → Nueva orden de compra**: fecha, moneda, condición de pago, proveedor (con consulta de RUC), fecha y lugar de entrega, y las líneas.

En cada línea:
- elija un producto del catálogo, que trae su descripción, unidad y valor de compra;
- o escriba solo la descripción, para un ítem de registro rápido que no está en el catálogo.

Luego indique la cantidad, el valor unitario sin IGV y si es gravado, exonerado o inafecto. Opcionalmente indique la cuenta y el centro de costo. El total se muestra mientras escribe.

Cada orden toma el número siguiente de la empresa: OC-000001, OC-000002…

Con **Imprimir o PDF** se obtiene la orden para firmar o enviar. Con **Enviar por correo** se envía al proveedor desde la cuenta de correo de la empresa (la de la configuración de facturación); queda registrado a quién y cuándo se envió.

### Registrar la compra

Al recibir la factura del proveedor, en la orden vaya a **Registrar la compra** e indique:
- el tipo de comprobante y su serie y número (F001-123);
- la fecha de emisión y el vencimiento;
- opcionalmente la fecha contable y, en dólares, el tipo de cambio.

contabb genera el asiento en el subdiario de compras:

| Línea | Cuenta |
| --- | --- |
| Cada línea de la orden (debe) | La cuenta de la línea; si no tiene, la del producto, la de su categoría o la de compras por defecto, con su centro de costo |
| IGV (debe) | La cuenta del IGV de la configuración |
| Total (haber) | La cuenta por pagar, con el proveedor como anexo, el documento y su vencimiento |

El documento entra al **registro de compras** y al PLE. Una cuenta de compras con destino (por ejemplo, la 60 con su 20/61) genera su asiento de destino como en cualquier comprobante.

No se puede registrar dos veces la misma factura de un proveedor. Si anula el asiento, la orden vuelve a quedar **por registrar** y se puede corregir y registrar de nuevo.

### Estados de una orden

| Estado | Significado |
| --- | --- |
| por registrar | Emitida; se puede modificar, enviar, anular o registrar |
| registrada | Su compra ya tiene asiento |
| anulada | Ya no se registrará |
