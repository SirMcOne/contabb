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

Requiere el permiso **pos** para vender y **pos_config** para configurar.

## Configuración

En **Punto de venta → Configuración**:

1. Indique las **cuentas de los medios de pago**: tarjeta, Yape / Plin y transferencia. Son cuentas de caja y bancos (10) y, si la cuenta lo exige, se indica su anexo (la cuenta corriente).
2. Cree las **cajas**. Para cada una indique:
   - la serie de boletas, y la de facturas si la caja las emite (deben estar habilitadas en Facturación → Configuración);
   - la **lista de precios**, si la caja no vende al precio del producto;
   - la **cuenta del efectivo** (por ejemplo, 101101).

Los recibos de cobranza del cierre usan el **subdiario de cobranzas** de la configuración de ventas.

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

Cuente el efectivo del cajón, escríbalo y pulse **Cerrar turno**. contabb muestra el **faltante** o **sobrante**.

Al cerrar, los pagos se registran como **recibos de cobranza**: uno por medio de pago y día, contra la cuenta de la caja o la del medio. Así, las cuentas por cobrar de los comprobantes quedan saldadas.

Las ventas cuyo comprobante aún no tiene asiento (no aceptado) quedan con el **cobro por registrar**. Cuando el comprobante sea aceptado, use **Registrar cobros pendientes** en el turno.

**Turnos de caja** lista los turnos con sus ventas, y marca los que tienen cobros por registrar.
