# Catálogo, compras y proveedores

Un solo catálogo de productos y servicios para vender y comprar, listas de precios para las órdenes de venta, y el ciclo de compras completo:

1. un área pide lo que necesita (**requerimiento**) y se aprueba;
2. se registran las **cotizaciones** de los proveedores y se comparan en el **cuadro comparativo**;
3. la cotización elegida se convierte en **orden de compra**, que se aprueba si supera el monto configurado;
4. se registra la **recepción** de los bienes o la **conformidad** del servicio;
5. con la factura del proveedor se **registra la compra**, cruzando lo pedido, lo recibido y lo facturado;
6. la factura queda en **cuentas por pagar**, se **programa** su pago, se aprueba y se **paga**, con su detracción o retención;
7. se **evalúa** al proveedor.

Cada paso es opcional: se puede hacer una orden de compra sin requerimiento, o registrar la factura sin recepción.

## Permisos

- **facturacion**: registrar y modificar productos, categorías y listas de precios.
- **requerimientos**: registrar y corregir requerimientos de compra.
- **compras**: cotizaciones, órdenes de compra, recepciones, registrar las compras, programar y pagar, evaluar proveedores y configurar compras.
- **compras_aprobar** (aprobar compras): aprobar o rechazar requerimientos, y aprobar órdenes de compra y programaciones de pago.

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
| Código de barras | El que lee el lector del punto de venta, si no es el código del producto |
| Área y almacén de venta | Para el punto de venta: el área agrupa las ventas y les da su centro de costo; el almacén de venta es de donde sale el bien en cualquier caja |

### Bienes inventariables y de registro rápido

Llevar inventarios es **opcional**. Se activa en **Compras → Configuración → La empresa lleva inventarios**.

- **Sin inventarios**: todos los ítems son de **registro rápido**. Se eligen en una orden de venta, de compra o en un comprobante solo para no volver a escribir su descripción, precio y cuenta.
- **Con inventarios**: puede marcar como **inventariables** los bienes cuyo stock quiere controlar (kardex, almacenes, costo de ventas). Los servicios y los bienes que deje sin marcar siguen siendo de registro rápido.

Para desactivar los inventarios, primero desmarque los productos inventariables.

El control de stock (almacenes, kardex, lotes, tomas de inventario y costo de ventas) se explica en el manual **Inventarios**.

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
- la **condición de pago** que proponen las órdenes nuevas;
- el **monto desde el cual las órdenes requieren aprobación**, en soles (las órdenes en dólares se convierten al tipo de cambio de su fecha). Vacío: ninguna requiere aprobación;
- si la factura se registra **solo cuando la orden está recibida por completo**;
- para los pagos: el **subdiario de pagos**, la cuenta que paga las detracciones (vacía: la misma del pago), si la empresa es **agente de retención** del IGV y la cuenta de las retenciones (401141);
- en **Cuentas bancarias de la empresa**, el **banco**, el **número** y el **CCI** de cada cuenta de caja y bancos (10) que paga. Con ellos se
  decide a qué cuenta de cada proveedor va la transferencia y, cuando estén disponibles, el formato del archivo de pagos de cada banco.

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
- opcionalmente la fecha contable y, en dólares, el tipo de cambio;
- opcionalmente el **total de la factura**: si no coincide con el de la orden, no se registra (corrija la orden o pida una nota de crédito).

Si la configuración lo exige, la orden debe estar **recibida por completo** antes de registrar la factura. Así se cruzan las tres partes: lo pedido (la orden), lo recibido (las recepciones) y lo facturado.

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
| por aprobar | Su total alcanza el monto que requiere aprobación; se puede modificar o anular, pero no enviar, recibir ni registrar |
| por registrar | Aprobada o sin necesidad de aprobación; se puede modificar, enviar, recibir, anular o registrar |
| registrada | Su compra ya tiene asiento |
| anulada | Ya no se registrará |

Modificar una orden aprobada le quita la aprobación. Una orden con recepciones no se modifica ni se anula: anule antes sus recepciones.

## Requerimientos

En **Compras → Requerimientos y cotizaciones → Nuevo requerimiento** indique la fecha, quién lo solicita, el centro de costo, el motivo, para cuándo se requiere y las líneas: un producto del catálogo o solo la descripción, con su cantidad. Cada requerimiento toma el número siguiente: RQ-000001…

Queda **pendiente** hasta que un usuario con permiso para aprobar compras lo **apruebe** o lo **rechace** con una nota. Un requerimiento rechazado se corrige y vuelve a quedar pendiente. Cuando se genera su orden de compra, pasa a **atendido**.

## Cotizaciones y cuadro comparativo

En un requerimiento aprobado, **Registrar cotización** pide el proveedor, la fecha, su número de cotización, la moneda, la condición de pago, el plazo de entrega en días, la validez y el valor sin IGV de cada línea. Deje en blanco las líneas que el proveedor no cotiza.

El **cuadro comparativo** muestra las cotizaciones lado a lado:
- en cada línea se resalta el **menor precio**;
- en verde, la cotización que cotiza todo con el **menor total**;
- debajo, el plazo de entrega, la condición de pago y la validez.

Si las cotizaciones están en monedas distintas, no se resaltan: compárelas al tipo de cambio del día.

Con **Elegir** se genera la orden de compra con las líneas cotizadas a sus precios, el centro de costo del requerimiento y la entrega según el plazo. Revise la orden antes de enviarla. No se elige una cotización vencida.

## Recepción y conformidad

En la orden, **Recepción o conformidad** registra lo que llegó: la fecha, la guía de remisión del proveedor y la cantidad recibida de cada línea (para un servicio, su conformidad). Se puede recibir en varias partes, pero nunca más de lo pedido. Cada recepción toma un número: RC-000001…

La orden muestra cuánto se recibió de cada línea. Una recepción errada se anula.

## Cuentas por pagar

**Compras → Cuentas por pagar** muestra los documentos de proveedores con saldo a una fecha, tomados de los asientos: la factura abona la cuenta 42 o 43 con su documento y los pagos la cargan con el mismo documento. Para cada documento: el importe, el saldo, los días vencidos o por vencer y lo ya programado para pagar. Arriba, la **antigüedad de saldos** por moneda: por vencer, de 1 a 30, de 31 a 60, de 61 a 90 y más de 90 días.

Incluye las facturas registradas desde una orden y las registradas directamente en un comprobante, siempre que la línea de la cuenta por pagar lleve el documento.

## Programación de pagos

En **Compras → Programación de pagos → Programar pagos** elija la moneda, la fecha del pago, la cuenta de caja o bancos (10) y su anexo si lo pide, la referencia (transferencia o cheque) y marque los documentos a pagar. Para cada uno puede cambiar:

- el **importe a pagar**: un pago parcial deja el resto por pagar;
- la **detracción**: para facturas desde S/ 700 se propone a la mayor tasa de la tabla 54 de los productos de su orden de compra, redondeada a soles enteros, con su **bien o servicio** (el código de la tabla 54), que puede cambiar;
- la **retención**: si la empresa es agente de retención, se propone el 3 % para las facturas desde S/ 700 que no tienen detracción.

Revise siempre lo propuesto: por ejemplo, no se retiene a un proveedor que es buen contribuyente o agente de retención. La detracción solo se programa en soles. Cada programación toma un número: PP-000001…

La programación queda **pendiente** hasta que la apruebe un usuario con permiso para aprobar compras. Ya **aprobada**, **Registrar pago** pide la fecha del pago y la constancia de depósito de cada detracción, y genera el asiento en el subdiario de pagos:

| Línea | Cuenta |
| --- | --- |
| Cada documento (debe) | Su cuenta por pagar, con el proveedor y el documento |
| Lo que recibe el proveedor (haber) | La cuenta de caja o bancos |
| Cada detracción (haber) | La cuenta que paga las detracciones, con la constancia en la glosa |
| Las retenciones (haber) | La cuenta de retenciones del IGV |

La constancia de la detracción pasa al **registro de compras** del documento. Si anula el asiento del pago, la programación vuelve a quedar aprobada.

### Depósito masivo de las detracciones

Una programación aprobada (o pagada) con detracciones tiene el botón **Descargar archivo para SUNAT**: el archivo de texto del **depósito
masivo de detracciones** por internet, con el formato del instructivo de SUNAT (caso del adquiriente). Súbalo en SUNAT Operaciones en Línea →
Detracciones → Depósito masivo, pague el total con su banco y escriba el número de cada constancia antes de **Registrar pago**.

- Cada programación toma un **número de lote** (año y correlativo: 260001, 260002…), que va en el nombre del archivo
  (D + RUC + lote + .txt); si lo descarga de nuevo, sale el mismo lote.
- Cada proveedor debe tener registrada su **cuenta de detracciones** del Banco de la Nación en su ficha, y cada documento su bien o servicio.
  El archivo no se genera mientras falte algún dato; el mensaje dice cuál.
- El periodo es el mes de emisión del comprobante; las notas de débito y los tickets van como factura, como pide SUNAT.

### Transferencias a los proveedores

La programación muestra a qué cuenta va el pago de cada proveedor, por lo que recibe (el importe menos la detracción y la retención): a su
cuenta en el **mismo banco** de la cuenta que paga o, si no tiene, a su **cuenta principal** por su CCI (transferencia **interbancaria**). Si
a un proveedor le falta la cuenta, se indica en la tabla. El archivo para el aplicativo de cada banco se agregará con el formato de ese banco.

## Comprobantes de retención electrónicos

Como agente de retención, la empresa debe emitir un **comprobante de retención electrónico** (tipo 20) al proveedor cuando le paga reteniendo el 3 %.

**Requisitos:**

- una serie que empiece con **R** (por ejemplo R001), en **Facturación → Configuración**;
- el **certificado digital** y el **usuario secundario SOL** en la configuración de facturación.

Los comprobantes de retención van **directo a SUNAT**, aunque los demás comprobantes se envíen por NUBEFACT.

**Para emitirlos:**

1. Registre el pago de la programación.
2. En la programación pagada, pulse **Generar los comprobantes de retención**. Se crea un borrador por proveedor, con cada factura pagada:
   - su fecha de emisión y su importe total, tomados del registro de compras;
   - lo pagado, lo retenido y el neto pagado en soles;
   - el tipo de cambio de venta del día del pago, si la factura es en dólares.
3. Revise el borrador y pulse **Enviar a SUNAT**.

contabb verifica que cada retención sea el 3 % de lo pagado y que el documento sea una factura o nota de débito registrada.

Desde el comprobante se descargan el **XML** y el **CDR** y se imprime la representación impresa. **Compras → Comprobantes de retención** los lista por mes.

**Si hay un error:**

- **Aceptado:** se anula con **Revertir** (comunicación de reversión ante SUNAT). Si SUNAT aún la procesa, use **Consultar reversión**.
- **Rechazado o borrador sin número:** se elimina y se vuelve a generar desde la programación.

## Proveedores

**Compras → Proveedores** resume a los proveedores de las órdenes de compra: cuántas órdenes, cuánto se les compró en soles y en dólares, el porcentaje de **entregas a tiempo** (órdenes recibidas por completo hasta su fecha de entrega) y su **evaluación** promedio.

En la ficha de un proveedor se ven sus documentos por pagar, sus órdenes y sus evaluaciones, y se registra una evaluación nueva, general o de una orden, calificando del 1 (malo) al 5 (excelente) la **calidad**, el **cumplimiento de plazo**, el **precio** y el **servicio**.

En **Cuentas bancarias** se registran las cuentas del proveedor: banco, tipo (corriente o ahorros), moneda, número y **CCI** (20 dígitos que
empiezan con el código del banco), y cuál es la **principal** de cada moneda. La **cuenta de detracciones** es la del Banco de la Nación, de
11 dígitos. Los proveedores sin órdenes de compra, a los que se les debe por un comprobante registrado en contabilidad, también tienen ficha
desde la programación de pagos.
