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
