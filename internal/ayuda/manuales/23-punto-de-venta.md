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
del que sale cada producto.

## Configuración

En **Punto de venta → Configuración**:

1. Indique las **cuentas de los medios de pago**: tarjeta, Yape / Plin y transferencia. Son cuentas de caja y bancos (10) y, si la cuenta lo exige, se indica su anexo (la cuenta corriente).
2. Cree las **cajas**. Para cada una indique:
   - la serie de boletas, y la de facturas si la caja las emite (deben estar habilitadas en Facturación → Configuración);
   - la **lista de precios**, si la caja no vende al precio del producto;
   - el **almacén** del que salen sus ventas, si la empresa lleva inventarios (si no se indica, el de la configuración de inventarios);
   - la **cuenta del efectivo** (por ejemplo, 101101).
3. Indique las cuentas de la **diferencia de caja**: la de faltantes (un gasto 659, o una cuenta por cobrar al cajero 141) y la de sobrantes (759).
4. Elija qué hacer con la **venta sin stock**: venderla igual, venderla y avisar, o no venderla.
5. Si quiere ver las ventas por sector del negocio, cree las **áreas** (ver abajo).

Los recibos de cobranza del cierre y el asiento de la diferencia de caja usan el **subdiario de cobranzas** de la configuración de ventas.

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

En **Punto de venta → Vender**, cada caja muestra si tiene un turno abierto. Para abrirlo, indique el **fondo de caja** (el sencillo con que empieza) y pulse **Abrir turno**.

Una caja tiene un solo turno abierto a la vez.

## Vender

1. Escriba o lea con el lector el **código** de cada producto. La lista sugiere los productos por código o descripción, con su precio con IGV. La cantidad es 1 si no se indica.
2. Elija **boleta** o **factura**:
   - La boleta va a «clientes varios» si no se indica el documento. Una boleta de más de S/ 700 requiere el DNI.
   - La factura requiere el RUC, el nombre y la dirección. Si el cliente ya está registrado, se completan solos.
3. Indique el **pago**:
   - En **efectivo**, lo que entrega el cliente: la pantalla calcula el vuelto.
   - Con **tarjeta**, **Yape / Plin** o **transferencia**, el importe y la referencia (el número del voucher u operación).
   - Se puede combinar: parte con tarjeta y el resto en efectivo.
   - Si no se escribe ningún pago, se cobra el total en efectivo exacto.
4. **Cobrar y emitir** registra la venta y envía el comprobante. Después, **Último comprobante** lo abre para imprimir el ticket en PDF.

No se venden en el punto de venta los productos con precio en dólares ni los que se controlan por número de serie: véndalos desde Facturación.

Si el comprobante no se puede enviar (por ejemplo, sin conexión), la venta queda registrada con su comprobante en borrador. Envíelo después desde **Facturación → Pendientes de envío**.

### Ingresos y retiros de efectivo

Durante el turno, registre lo que entra o sale del cajón que no es una venta, con su motivo: un retiro a la caja fuerte, el sencillo que se trae para el vuelto. Cuentan en el efectivo esperado.

## Cerrar el turno

En **Arqueo y cierre**, el **efectivo esperado** es:

> fondo + ventas en efectivo + ingresos − retiros

Cuente el efectivo del cajón, escríbalo y pulse **Cerrar turno**. contabb muestra el **faltante** o **sobrante** y lo contabiliza:

| Diferencia | Asiento |
| --- | --- |
| Faltante | Cargo a la cuenta de faltantes, abono a la cuenta del efectivo de la caja |
| Sobrante | Cargo a la cuenta del efectivo de la caja, abono a la cuenta de sobrantes |

Si falta la cuenta o el subdiario, el turno se cierra igual y la diferencia queda **sin contabilizar**: complete la configuración y use
**Contabilizar la diferencia** en el turno.

Al cerrar, los pagos se registran como **recibos de cobranza**: uno por medio de pago y día, contra la cuenta de la caja o la del medio. Así, las cuentas por cobrar de los comprobantes quedan saldadas.

Las ventas cuyo comprobante aún no tiene asiento (no aceptado) quedan con el **cobro por registrar**. Cuando el comprobante sea aceptado, use **Registrar cobros pendientes** en el turno.

El turno muestra además el **desglose de las ventas**:

- por tipo de documento: boletas, facturas;
- por almacén: de dónde salieron los bienes;
- por área.

**Turnos de caja** lista los turnos con sus ventas, y marca los que tienen cobros por registrar.

## Stock al vender

Con **Vender y avisar** o **No vender**, cada venta revisa el stock de sus bienes inventariables en el almacén del que salen. El disponible es
el del kardex menos lo vendido en comprobantes de caja que aún no se aceptan, porque el kardex solo descuenta los comprobantes aceptados.

## Ventas por área

**Punto de venta → Ventas por área** suma, entre dos fechas, el valor de venta sin impuestos de los comprobantes aceptados de las cajas, por área
y centro de costo. Las notas de crédito restan.
