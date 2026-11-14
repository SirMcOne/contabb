# Comprobantes contables y periodos

Cómo registrar asientos, corregirlos o anularlos, y cerrar el mes.

## Registrar un comprobante

1. Vaya a **Contabilidad → Nuevo comprobante**.
2. Elija el **subdiario** y la **fecha**. El número se asigna solo, correlativo por subdiario y mes.
3. Elija la **moneda** (MN o US). En dólares, elija la **conversión** y revise el **tipo de cambio** que contabb propone para la fecha.
4. Escriba la **glosa** del asiento.
5. Registre las líneas con **+ Línea**: cuenta, debe o haber, importe y, según la cuenta, anexo, centro de costo, tipo y número de documento, fechas y glosa de la línea.
6. Pulse **Grabar**, o **Grabar y registrar otro** para seguir con el siguiente.

### Validaciones al grabar

- El **debe debe ser igual al haber**. Si la diferencia es solo de redondeo por el tipo de cambio, contabb la ajusta.
- Cada línea cumple las reglas de su cuenta: anexo, centro de costo, documento o vencimiento obligatorios.
- El periodo no debe estar **cerrado**.

### Diferencia de cambio realizada

Un asiento en dólares que **cancela documentos en dólares** (una cobranza, un pago) no convierte esas líneas al tipo de cambio del día: cada
documento sale con **sus propios soles**, los del tipo de cambio con que se registró (si se cancela todo su saldo, todos los soles que le
quedan; si es parcial, la parte proporcional). El dinero y las demás líneas se convierten al tipo de cambio del asiento, y la diferencia en
soles va sola a la cuenta de **ganancia** (haber) o de **pérdida** (debe) por diferencia de cambio, en una línea sin dólares. Así el
documento queda sin saldo en las dos monedas.

Por ejemplo, una factura de US$ 100 registrada a 3.519 (S/ 351.90) que se paga a 3.610 (S/ 361.00) deja una pérdida de S/ 9.10.

Las cuentas se indican en **Empresa**. Un asiento con soles fijados por la diferencia de cambio no se modifica desde el formulario: se anula
y se registra de nuevo desde su módulo. El ajuste de los saldos abiertos al tipo de cambio de cierre del mes no se hace todavía.

### Líneas automáticas

Al grabar, contabb agrega las líneas de las **cuentas automáticas**: el destino de los gastos (clase 9 contra 79) y la variación de existencias (20/61), según el plan de cuentas y los centros de costo. Esas líneas se marcan como automáticas y se recalculan cada vez que se modifica el asiento.

### Registro de compras y ventas

Si el subdiario es de **compras** o de **ventas**, el comprobante genera el documento del registro con base imponible, IGV, otros tributos y total. Ver el manual de Registros, PLE y SIRE.

## Consultar, modificar y anular

En **Contabilidad → Comprobantes** se listan los asientos del periodo. Pulse un número para verlo.

- **Modificar**: cambia las líneas mientras el periodo esté abierto.
- **Anular**: el comprobante queda con estado anulado y deja de sumar en los libros (requiere el permiso de anular).

Los asientos que generan otros módulos (facturación, activos, letras, alquileres) se corrigen desde su módulo de origen.

## Periodos

En **Contabilidad → Periodos** se ven los meses del año con su estado.

- **Cerrar** un mes impide registrar, modificar o anular comprobantes con fecha en ese mes.
- **Reabrir** lo vuelve a permitir.

Ambas acciones requieren el permiso de cerrar y reabrir periodos. El mes 0 corresponde a la apertura del ejercicio.
