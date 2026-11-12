# Tesorería

El menú **Tesorería** concilia las cuentas bancarias con los extractos del banco y proyecta el flujo de caja. Requiere el permiso **tesorería**.

## Bancos y conciliación

**Tesorería → Bancos y conciliación** muestra el saldo en libros de las cuentas de caja y bancos (10) y los extractos importados de cada una, con los movimientos que faltan conciliar.

### Importar el extracto

1. Descargue el extracto de la banca por internet en Excel o CSV.
2. En **Importar extracto**, elija la cuenta contable del banco e indique el **saldo inicial** y el **saldo final** del extracto.
3. Pegue los movimientos o suba el archivo. Cada línea es un movimiento con uno de estos formatos:
   - `fecha;descripción;operación;importe`, con el importe en negativo para los cargos;
   - `fecha;descripción;operación;cargo;abono`.

Se aceptan comas, punto y coma o tabulaciones como separador, y fechas como 06/10/2026 o 2026-10-06. Las líneas de títulos y de saldos se omiten.

contabb rechaza el extracto si:

- el saldo inicial más los movimientos no da el saldo final;
- ya hay otro extracto de la cuenta con movimientos en esas fechas.

### Cruce automático

Al importar, cada movimiento se cruza con una línea de la cuenta en un asiento vigente que tenga:

- el mismo importe y el mismo signo (un abono del banco con un cargo en libros);
- una fecha a no más de cinco días;
- de preferencia, el número de operación en la glosa o en el documento.

El botón **Conciliar automáticamente** repite el cruce, por ejemplo después de registrar asientos que faltaban.

### Cruce a mano y asientos del banco

En el extracto, cada movimiento sin conciliar ofrece:

- **Conciliar** con una de las líneas del libro del mismo importe.
- **Registrar asiento**, para lo que el banco movió y los libros aún no tienen: comisiones, ITF, intereses, transferencias recibidas. Indique la contrapartida, y el centro de costo si la cuenta lo exige. El asiento se registra en el subdiario de la **configuración** y queda conciliado.

**Deshacer** libera el movimiento y la línea del libro. Si se anula un asiento conciliado, su movimiento vuelve a quedar pendiente.

### Estado de conciliación

**Conciliación bancaria** explica, a la fecha final del extracto, la diferencia entre el saldo del banco y el de los libros:

| Concepto | Qué es |
| --- | --- |
| Depósitos en tránsito | En libros, aún no en el banco |
| Cheques y pagos no cobrados | En libros, aún no cargados por el banco |
| Abonos no contabilizados | En el banco, aún no en libros |
| Cargos no contabilizados | En el banco, aún no en libros |

Con todo explicado, la **diferencia** es cero. El reporte se puede imprimir y archivar con el extracto.

Se asume que el saldo inicial del primer extracto importado coincide con los libros a esa fecha. Empiece por un mes ya cuadrado.

## Flujo de caja

**Tesorería → Flujo de caja** proyecta el saldo de caja y bancos por **13 semanas** o **6 meses**, en soles o en dólares:

- **Saldo inicial**: caja y bancos de la moneda hoy.
- **Cobros**: el saldo de las cuentas por cobrar, en el periodo de su vencimiento.
- **Pagos**: el saldo de las cuentas por pagar, en el periodo de su vencimiento.
- **Otros ingresos y egresos**: las partidas del flujo.

Lo vencido se cuenta en el primer periodo. La tarjeta **Primer saldo negativo** señala el periodo en que la caja no alcanza. El detalle de la proyección lista cada documento y partida.

Debajo, el **flujo real** suma lo que entró y salió de caja y bancos en los últimos seis meses, sin las transferencias entre cuentas propias.

### Partidas del flujo

En **Tesorería → Partidas del flujo** registre los ingresos y egresos que no están en las cuentas por cobrar o por pagar: planilla, alquileres, impuestos, cuotas de préstamos. Una partida **mensual** se repite el mismo día de cada mes hasta la fecha indicada, o sin fin.

## Configuración

Elija el **subdiario** de los asientos que se registran desde el extracto.
