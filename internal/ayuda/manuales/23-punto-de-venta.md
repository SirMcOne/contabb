# Punto de venta

El menú **Punto de venta** cobra en el mostrador:

- abre un turno por caja, con su fondo;
- vende con lector de código de barras o escribiendo el código;
- emite la boleta o factura en el momento;
- cierra el turno con el arqueo del efectivo.

Cada venta es un comprobante electrónico como los de **Facturación**, así que:

- el **inventario** sale de su kardex;
- el **asiento de venta** se genera al ser aceptado;
- el comprobante aparece en el **registro de ventas**.

Requiere el permiso **pos** para vender y **pos_config** para configurar. El permiso **pos_almacen** deja elegir, al vender, el almacén
del que sale cada producto; **pos_precios**, otra lista de precios que la de la caja; **pos_credito**, vender al crédito y dejar
notas de venta por pagar; y **pos_anular**, anular productos ya enviados a cocina. Los mozos llevan **pos_pedidos**: toman pedidos de mesas,
para llevar y delivery, los envían a cocina y dan la precuenta, pero no cobran ni abren turnos.

## Configuración

En **Punto de venta → Configuración**:

1. Indique las **cuentas de los medios de pago**: tarjeta, Yape / Plin y transferencia. Son cuentas de caja y bancos (10) y, si la cuenta lo exige, se indica su anexo (la cuenta corriente).
   Para cobrar con **tarjeta** o **transferencia en dólares**, indique también sus cuentas en moneda extranjera (por ejemplo, la cuenta
   corriente en dólares, 104). Yape y Plin solo operan en soles.
2. Cree las **cajas**. Para cada una indique:
   - la serie de boletas, y la de facturas si la caja las emite (deben estar habilitadas en Facturación → Configuración);
   - la **lista de precios**, si la caja no vende al precio del producto;
   - el **almacén** del que salen sus ventas, si la empresa lleva inventarios (si no se indica, el de la configuración de inventarios);
   - la **pantalla de venta**: lista, pensada para el lector de código de barras, o **cuadrícula** con un botón por producto agrupados por
     categoría, pensada para pantallas táctiles;
   - el **ancho del ticket**: 80 o 58 mm, según la impresora térmica;
   - con el **envío directo a SUNAT**, cómo salen los **comprobantes**: **solo firmar al cobrar** (por defecto: el comprobante se numera y
     firma al instante, el ticket se imprime sin esperar a SUNAT y se envía al cerrar el turno) o **firmar y enviar al cobrar**. Con NUBEFACT
     el comprobante siempre se envía al cobrar, porque el OSE firma y envía a la vez;
   - qué **atiende**: mostrador, para llevar, delivery y mesas;
   - si **carga consumos a las habitaciones del hotel** (ver el manual de Hotel, «Cargo a habitación»);
   - la **cuenta del efectivo** (por ejemplo, 101101) y, si la caja recibe dólares en efectivo, la **cuenta del efectivo en dólares**
     (por ejemplo, 101102, caja en moneda extranjera).
3. Indique las cuentas de la **diferencia de caja**: la de faltantes (un gasto 659, o una cuenta por cobrar al cajero 141) y la de sobrantes (759).
4. Elija qué hacer con la **venta sin stock**: venderla igual, venderla y avisar, o no venderla.
5. Si las cajas emiten **notas de venta**, márquelo e indique la **cuenta de anticipos de clientes** (por ejemplo 122101).
6. Si quiere ver las ventas por sector del negocio, cree las **áreas** (ver abajo).
7. Si vende platos con receta, elija **Descargar al cerrar el turno** en «Insumos de las recetas» (ver abajo).
8. Para restaurantes, cree las **mesas** (código, nombre, zona y capacidad) y, si cobra delivery, indique el **producto del recargo de
   delivery** (un servicio del catálogo).

Los recibos de cobranza del cierre y el asiento de la diferencia de caja usan el **subdiario de cobranzas** de la configuración de ventas.

### Tipo de cambio comercial

La empresa tiene **un tipo de cambio comercial**, el mismo para todas las cajas y para el hotel: en **Configuración → Tipo de cambio
comercial** se fija la compra y la venta de un día, o los **márgenes** sobre el de SUNAT para los días sin tipo fijado. Los dólares que
entrega el cliente valen la **compra**. Los asientos, el registro de ventas y el IGV usan siempre el tipo de cambio de SUNAT, y la
diferencia va a la cuenta de diferencia de cambio de la empresa (ver **Empresa**).

### Áreas

Un **área** agrupa lo que se vende: cocina, bar, mostrador, panadería, ferretería. Cada área tiene:

- un **centro de costo**, que va en la línea de ventas (70) del asiento de cada comprobante;
- un **almacén**, opcional, del que salen los bienes del área en lugar del de la caja.

El área se asigna a la **categoría** de productos o, para un producto en particular, en su ficha. Así se puede saber cuánto vendió la cocina y
cuánto la barra aunque los platos no lleven stock.

### De qué almacén sale cada producto

Un bien inventariable vendido en caja sale, en este orden, del almacén:

1. que eligió el cajero en la línea (solo con el permiso **pos_almacen**);
2. de venta del producto, indicado en su ficha;
3. de su área;
4. de la caja;
5. de la configuración de inventarios.

### Código de barras

El lector encuentra el producto por su **código** o por el **código de barras** de su ficha. Use el código de barras cuando el código interno del
producto no es el que trae impreso.

## Abrir el turno

En **Punto de venta → Vender**, cada caja muestra si tiene un turno abierto. Para abrirlo, indique el **fondo de caja** (el sencillo con que empieza) y, si la caja recibe dólares, el **fondo en dólares**, y pulse **Abrir turno**.

Una caja tiene un solo turno abierto a la vez.

## Vender

1. Escriba o lea con el lector el **código** de cada producto. La lista sugiere los productos por código o descripción, con su precio con IGV. La cantidad es 1 si no se indica.
2. Elija **boleta** o **factura**:
   - La boleta va a «clientes varios» si no se indica el documento. Una boleta de más de S/ 700 requiere el DNI.
   - La factura requiere el RUC, el nombre y la dirección.
   - Al escribir un DNI (8 dígitos) o un RUC (11), el nombre, la dirección y el correo se completan solos: los del cliente registrado o, si es
     nuevo, los de RENIEC o SUNAT (requiere la consulta de documentos configurada). Lo que el cajero escriba a mano no se reemplaza. Si se
     cobra antes de que termine la búsqueda, el comprobante igual toma los datos de SUNAT o RENIEC.
3. Indique el **pago**:
   - En **efectivo**, lo que entrega el cliente: la pantalla calcula el vuelto.
   - Con **tarjeta**, **Yape / Plin** o **transferencia**, el importe y la referencia (el número del voucher u operación).
   - Se puede combinar: parte con tarjeta y el resto en efectivo.
   - Si no se escribe ningún pago, se cobra el total en efectivo exacto.
   - En **dólares**: efectivo, tarjeta o transferencia en dólares, en US$. Valen la compra del tipo de cambio comercial del día. Se pueden
     combinar con soles: por ejemplo, US$ 50 y el resto en soles.
   - El **vuelto**: si el cliente paga solo con dólares y sobra, la pantalla sugiere el vuelto en dólares y muestra su equivalente en soles.
     El cajero elige en **Vuelto en** si lo entrega en soles o en dólares (automático: en dólares cuando solo se entregaron dólares). El
     vuelto en dólares sale de los dólares entregados; el vuelto en soles, primero de los soles entregados y el resto del cajón de soles.
     El turno registra cada salida en su moneda, para que el arqueo cuadre.
4. **Cobrar y emitir** registra la venta y envía el comprobante. Después, **Imprimir ticket** lo abre en el ancho de la impresora térmica,
   con el código QR, y **Último comprobante** muestra el comprobante completo.

En la vista de **cuadrícula**, cada toque en un producto agrega una unidad: en su fila si ya está en la venta, o en la primera fila
libre. Las pestañas de arriba cambian de categoría. El lector y el buscador siguen funcionando en la misma pantalla.

Atajos de teclado: **F2** cobra, **F4** pone la venta en espera y **Esc** borra el campo donde está el cursor.

Con el permiso **pos_precios**, el cajero puede elegir otra **lista de precios** para esa venta, por ejemplo la de mayoristas. El comprobante
sale con los precios de esa lista.

No se venden en el punto de venta los productos que se controlan por número de serie: véndalos desde Facturación.

### Boleta o factura en dólares

Si la empresa tiene tipo de cambio comercial para el día, la pantalla ofrece la **Moneda** del comprobante: **Soles** (la de siempre) o
**Dólares**. En dólares:

- Los **precios en soles** pasan a dólares a la **compra** del tipo de cambio comercial: es lo mismo que el cliente pagaría en dólares por la
  boleta en soles. Los productos con **precio en dólares** se venden a su precio, y solo en un comprobante en dólares.
- El comprobante lleva el **tipo de cambio de SUNAT** (venta) del día: con él se hacen su asiento, el registro de ventas y el IGV en soles.
- Se cobra **al contado**: el crédito, las notas de venta y el cargo a habitación siguen en soles.
- El cliente puede pagar en dólares o en **soles**: los soles (efectivo, tarjeta, Yape / Plin, transferencia) valen la **venta** del tipo de
  cambio comercial (el cliente compra los dólares). Por ejemplo, US$ 10 se pagan con S/ 10 × venta.
- El **vuelto**: en dólares, de los dólares entregados (los soles pagan primero). En **soles**, aunque el cliente haya pagado solo con
  dólares: los dólares pagan primero, los soles entregados se devuelven y los dólares que sobran se devuelven en soles a la **compra**,
  del cajón de soles. Por ejemplo, con US$ 20 por un consumo de US$ 3.84 y compra a 3.38, el vuelto es S/ 54.62. La pantalla muestra
  el vuelto en la moneda elegida en **Vuelto en**; el turno registra cada salida en su moneda, para que el arqueo cuadre.

El turno muestra el total vendido en soles y en dólares, y el desglose por documento, almacén y área separa las ventas en dólares. El
arqueo cuenta el dinero por su moneda, sea cual sea la del comprobante: los soles entregados por una boleta en dólares van al efectivo en
soles.

Si la caja envía al cobrar y el comprobante no se puede enviar (por ejemplo, sin conexión con SUNAT):

- con el **envío directo a SUNAT**, el comprobante queda **firmado**: numerado, con su XML y su hash. El ticket se imprime y se entrega al
  cliente como siempre, y el comprobante se envía después desde **Facturación → Pendientes de envío**, dentro del plazo de SUNAT;
- con **NUBEFACT**, que firma y envía en la misma operación, no se puede firmar sin enviar: el comprobante queda en borrador y se reintenta
  desde **Facturación → Comprobantes electrónicos**.

### Nota de venta

Con las notas de venta activadas, el cajero puede elegir **Nota de venta** en lugar de boleta o factura. La nota de venta es una **orden de
venta** de contabb: lleva la cuenta del cliente y el comprobante electrónico se emite después, por canje. Mientras tanto:

- no va a SUNAT ni genera asiento de venta;
- **descuenta el stock** al emitirse (el comprobante que la canjea ya no lo vuelve a descontar);
- aparece en **Facturación → Órdenes de venta**, desde donde se canjea, una o varias del mismo cliente, por su boleta o factura;
- cuenta como crédito usado en la línea de crédito del cliente.

Se puede cobrar en el momento o dejar **a cuenta** (ver venta al crédito). Al cerrar el turno:

- la opción **Emitir la boleta o factura de las notas de venta pagadas completas** las canjea de inmediato, con la serie de la caja, y su
  cobro va directo al comprobante;
- las notas pagadas que no se canjean registran su cobro como **anticipo** (cargo a la caja, abono a la cuenta de anticipos con el cliente
  como anexo y el documento OV). Cuando la nota se canjea y el comprobante es aceptado, **Aplicar los canjeados** en el turno (o el siguiente
  registro de cobros del turno) aplica el anticipo a la cuenta por cobrar del comprobante.

### Cargo a habitación

En una caja que carga consumos al hotel, **Cargo a habitación** deja la venta en la cuenta de una habitación en casa, sin cobro ni
comprobante: se elige la habitación y el folio, se imprime el **vale de cargo** para la firma del huésped y la recepción lo factura en el
check-out. El turno lo muestra aparte como **Cargos a habitación**. El detalle está en el manual de Hotel.

### Venta al crédito

Con el permiso **pos_credito**, el campo **Crédito** del pago es lo que el cliente queda debiendo. Requiere:

- el DNI o RUC del cliente;
- que el cliente tenga **línea de crédito** en **Ventas y CRM → Clientes y crédito**, no bloqueada;
- que la venta quepa en la línea disponible (si la configuración de ventas solo avisa, la venta sale con el aviso).

Con boleta o factura, el comprobante sale **al crédito**, con una cuota que vence en los días de la línea del cliente (30 si no tiene días),
y queda en las cuentas por cobrar: el cierre del turno no registra cobro por esa parte. Se puede combinar: parte en efectivo y el resto al
crédito. Con nota de venta, lo que queda a cuenta se cobra cuando se canjea. El turno muestra el total al crédito aparte del efectivo.

### Cuentas en espera

Cuando un cliente se demora (fue a traer algo, espera su pedido), **Poner en espera** guarda lo digitado con una referencia («señora del polo
rojo») y deja la caja libre para el siguiente cliente. Las cuentas en espera se ven arriba de la pantalla de venta:

- un clic en la cuenta la **recupera** para seguir agregando productos o cobrarla;
- **Guardar y seguir en espera** guarda los cambios sin cobrar;
- la **×** la anula.

El precio no se guarda en la cuenta: se toma de la lista de precios al cobrar. Las cuentas son de la caja, no del turno: al cerrar el turno
con cuentas en espera, contabb pide cobrarlas, anularlas o marcar **Dejar las cuentas en espera para el siguiente turno de la caja**.

### Ticket

El ticket es la representación impresa del comprobante en 80 o 58 mm: datos de la empresa, cliente, productos, totales, importe en letras,
código QR y hash. Se imprime desde el navegador; elija la impresora térmica en el diálogo de impresión. Para imprimir sin el diálogo, el
navegador del equipo de caja puede abrirse en modo quiosco (en Chrome, con la opción `--kiosk-printing`) con la impresora térmica como
predeterminada.

## Restaurante: mesas, para llevar y delivery

En una caja que atiende mesas, para llevar o delivery, **Mesas y pedidos** muestra el plano:

- las mesas **libres**, que se abren con el número de personas;
- las mesas **ocupadas**, con sus personas, productos y la hora en que se abrieron;
- los pedidos **para llevar** (con el nombre del cliente) y **delivery** (con nombre, teléfono y dirección). El delivery lleva el recargo
  configurado como primera línea.

### El pedido

En el pedido se **agregan** productos con su cantidad y una **nota para cocina** («sin hielo», «término medio»). Los productos nuevos quedan
**por enviar** hasta que se pulsa **Enviar a cocina** (o **Agregar y enviar a cocina**): forman una **ronda** y generan una **comanda por
área** que imprime comandas. Los productos de áreas sin comanda (por ejemplo, el mostrador) se marcan como enviados sin comanda; los que no
tienen área van a una comanda general.

- Un producto aún no enviado se **quita** sin más.
- Uno ya enviado solo se **anula** con el permiso **pos_anular** y un motivo; queda registrado y la cocina lo ve tachado.
- **Mover** pasa el pedido a otra mesa libre; **Unir** pasa sus productos y comandas a otro pedido abierto de la caja.

### Comandas y cocina

Al enviar una ronda se abre la página de sus comandas, que se imprime sola. En el diálogo de impresión elija la impresora de cocina. Para que
se imprima sin diálogo, abra el navegador de ese equipo en modo quiosco (en Chrome, `--kiosk-printing`) con la impresora de cocina como
predeterminada.

También se puede trabajar sin impresora: **Punto de venta → Cocina** muestra las comandas pendientes de cada área, la más antigua primero,
se actualiza cada 20 segundos y cada comanda se marca **Listo**.

### Precuenta y cobro

**Precuenta** imprime lo que falta cobrar del pedido con los precios de hoy, rotulado «No es comprobante de pago». **Cobrar** lleva el pedido a
la pantalla de venta, donde se elige boleta, factura o nota de venta y el pago. La **cuenta dividida** se cobra de dos formas:

- **por productos**: en la pantalla de venta deje solo lo que paga cada cliente (o baje las cantidades) y cobre; lo demás sigue pendiente en el
  pedido para el siguiente cobro;
- **en partes iguales**: desde la precuenta, **Cobrar dividida en N partes**. Cada cobro lleva la fracción de cada producto y la pantalla pasa
  sola a la siguiente parte; la última se lleva el resto, así las partes suman el total (con diferencias de redondeo de céntimos).

El pedido queda cobrado y la mesa libre cuando no le queda nada por cobrar. Un turno no se cierra con pedidos abiertos, salvo que se marquen para
el siguiente turno.

### Ingresos y retiros de efectivo

Durante el turno, registre lo que entra o sale del cajón que no es una venta, con su motivo y su moneda: un retiro a la caja fuerte, el sencillo que se trae para el vuelto. Cuentan en el efectivo esperado de su moneda.

## Cerrar el turno

En **Arqueo y cierre**, el **efectivo esperado** es:

> fondo + ventas en efectivo + ingresos − retiros − vuelto en soles de pagos en dólares

y, si la caja recibe dólares, los **dólares esperados**:

> fondo en dólares + efectivo en dólares cobrado (sin el vuelto en dólares) + ingresos − retiros en dólares

Cuente el efectivo del cajón, en soles y en dólares por separado, escríbalo y pulse **Cerrar turno**. Con **Enviar a SUNAT los comprobantes firmados del turno** (marcado por
defecto), el cierre envía primero los comprobantes firmados y luego registra sus cobros; los que no se puedan enviar quedan firmados en
**Facturación → Pendientes de envío**, y el turno muestra **Enviar a SUNAT** para reintentarlo y registrar sus cobros. contabb muestra el **faltante** o **sobrante** y lo contabiliza:

| Diferencia | Asiento |
| --- | --- |
| Faltante | Cargo a la cuenta de faltantes, abono a la cuenta del efectivo de la caja |
| Sobrante | Cargo a la cuenta del efectivo de la caja, abono a la cuenta de sobrantes |

La diferencia en dólares se contabiliza aparte, en un asiento en dólares contra la cuenta del efectivo en dólares de la caja.

Si falta la cuenta o el subdiario, el turno se cierra igual y la diferencia queda **sin contabilizar**: complete la configuración y use
**Contabilizar la diferencia** en el turno.

Al cerrar, los pagos se registran como **recibos de cobranza**: uno por medio de pago y día, contra la cuenta de la caja o la del medio. Así, las cuentas por cobrar de los comprobantes quedan saldadas.

Un recibo de un medio en dólares lleva la cuenta en moneda extranjera con los **dólares recibidos** al tipo de cambio de SUNAT del día, el
vuelto en soles que salió del cajón y los comprobantes por lo que pagaron en soles. La diferencia entre el tipo de cambio comercial y el de
SUNAT va sola a la cuenta de **ganancia** o **pérdida por diferencia de cambio** de la empresa.

Los comprobantes en dólares tienen sus propios recibos, en dólares: cada comprobante se salda a los soles con que se registró. Con dinero en
dólares, entran los dólares recibidos al tipo de cambio de SUNAT y, si hubo vuelto en soles, su salida del cajón; con dinero en soles,
entran los soles recibidos. La diferencia va igual a la cuenta de diferencia de cambio.

Un **adelanto** se cobra en soles o en dólares, y solo se aplica a un comprobante de su misma moneda (SUNAT no lo controla, contabb sí): si
el cliente quiere el comprobante en otra moneda, anule el adelanto con su nota de crédito o devuélvalo. El adelanto en dólares sin
comprobante se registra en la cuenta de anticipos en dólares; al aplicarlo, el anticipo y el comprobante salen cada uno a sus propios
soles y la diferencia va a diferencia de cambio.

Las ventas cuyo comprobante aún no tiene asiento (no aceptado) quedan con el **cobro por registrar**. Cuando el comprobante sea aceptado, use **Registrar cobros pendientes** en el turno.

El turno muestra además el **desglose de las ventas**:

- por tipo de documento: boletas, facturas;
- por almacén: de dónde salieron los bienes;
- por área.

**Turnos de caja** lista los turnos con sus ventas, y marca los que tienen cobros por registrar.

## Stock al vender

Con **Vender y avisar** o **No vender**, cada venta revisa el stock de sus bienes inventariables en el almacén del que salen. El disponible es
el del kardex menos lo vendido en comprobantes de caja que aún no se aceptan, porque el kardex solo descuenta los comprobantes aceptados.

## Descargo de insumos por receta

Un plato o una bebida preparada no se guarda en el almacén: se registra en el catálogo como bien **no inventariable** y se le hace una
**receta** en **Producción → Recetas** (cuánto rinde y qué materiales lleva, con su merma). Con el descargo activado, al cerrar el turno:

- por cada plato vendido en comprobantes aceptados y en notas de venta, se calculan sus materiales: cantidad vendida × material ÷ rendimiento ÷
  (1 − merma);
- los materiales salen del almacén del **área** del plato o, si el área no tiene, del de la caja o de la configuración de inventarios;
- se registra una **salida de inventario** (operación 10, documento TC y el número del turno) por almacén.

El turno muestra **Insumos de recetas descargados** con sus movimientos. **Recalcular descargo** anula esos movimientos y los vuelve a crear:
úselo cuando un comprobante del turno se acepte después del cierre, se anule una venta o se corrija una receta. Si el descargo no se pudo
registrar (por ejemplo, un material no es inventariable), el turno se cierra igual y el aviso lo indica.

El costeo mensual contabiliza la operación 10 contra la **cuenta del consumo en producción** de la configuración de inventarios: para un
restaurante, use allí su cuenta de costo de ventas o de consumo de insumos.

## Ventas por área

**Punto de venta → Ventas por área** suma, entre dos fechas, el valor de venta sin impuestos de los comprobantes aceptados de las cajas, por área
y centro de costo. Las notas de crédito restan.
