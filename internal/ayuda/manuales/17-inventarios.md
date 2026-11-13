# Inventarios

Llevar inventarios es **opcional** para cada empresa. Sin ellos, los productos del catálogo son ítems de registro rápido. Con ellos, contabb lleva el **stock**, el **kardex valorizado**, las **tomas de inventario**, el **costo de ventas** del mes y los libros electrónicos **12.1** y **13.1**, solo de los bienes marcados como **inventariables**.

## Permisos

- **inventario**: almacenes, movimientos, tomas de inventario, contabilizar el costeo y configurar inventarios.

Sin este permiso se puede consultar el stock, el kardex y el costeo.

## Puesta en marcha

1. En **Compras → Configuración** marque **La empresa lleva inventarios**.
2. En **Inventarios → Almacenes** registre los almacenes, con su código de establecimiento de SUNAT (0000 para el domicilio fiscal).
3. En **Inventarios → Configuración** elija:
   - el **método de valuación**: promedio ponderado (por defecto) o PEPS;
   - el **inicio de los inventarios**: los documentos anteriores no mueven el stock;
   - el **almacén** de las compras y las ventas (el punto de venta puede usar otro por caja, por área o por producto: ver su manual);
   - para el asiento del costeo, el **subdiario** y las cuentas de **faltantes**, **sobrantes** y **otras salidas**, y las del **consumo en producción** y la **producción terminada** si la empresa elabora sus productos (ver el manual de producción).
4. En la ficha de cada bien a controlar, marque **Inventariable** y, si corresponde, **Controlar por lotes** y el **stock mínimo**. En su **categoría**, indique la cuenta de **existencias** (20) y la de **costo de ventas** (69).
5. Registre el **saldo inicial** de cada bien: una entrada con la operación **16 · Saldo inicial**, en la fecha de inicio, con su cantidad y costo.

## Qué mueve el stock

El kardex se calcula con los documentos que ya registra en contabb, sin digitar nada dos veces:

| Documento | Movimiento |
| --- | --- |
| Recepción de una orden de compra | Entrada (02 · compra) al valor de la orden, en el almacén que elija |
| Guía de remisión aceptada con motivo venta | Salida (01 · venta) |
| Factura o boleta de una orden de venta entregada con guías | No mueve: lo mueven las guías |
| Factura o boleta aceptada **sin** guía de venta | Salida (01 · venta) |
| Nota de crédito aceptada por anulación o devolución | Entrada (24 · devolución del cliente) al costo vigente |
| Movimiento registrado a mano | Entrada, salida o transferencia |

Una venta con guía se descarga **una sola vez**, con la guía. Los comprobantes y guías emitidos en el **ambiente de prueba** no mueven el stock. Las recepciones de órdenes en dólares se valorizan al tipo de cambio de venta de su fecha.

## Movimientos a mano

En **Inventarios → Movimientos** registre:

- **entradas**: saldo inicial, compras sin orden de compra, importaciones, entradas de producción, devoluciones de clientes, préstamos…;
- **salidas**: mermas, desmedros, destrucción, retiros, donaciones, promociones, salidas a producción, devoluciones al proveedor…;
- **transferencias** entre almacenes: no cambian el costo.

Cada movimiento indica la operación de la tabla 12 de SUNAT, el almacén, el documento que lo sustenta (tabla 10) y los bienes con su cantidad. El saldo inicial, las compras y las importaciones llevan su **costo unitario** en soles, sin IGV. Las demás entradas pueden quedar al costo vigente. Un movimiento errado se anula.

## Lotes

Los bienes marcados **Controlar por lotes** piden el lote al recibirlos o al registrar su entrada, con su vencimiento. Una salida sin lote, como una venta, toma primero los **lotes que vencen antes**. Las existencias muestran el stock por almacén y lote.

## Números de serie

Los bienes de alto valor (equipos, celulares, motores…) se siguen **por unidad**. Marque **Controlar por número de serie** en su ficha; un bien se controla por lotes o por series, no por ambos.

Las series entran y salen con los documentos que mueven el bien:

| Documento | Movimiento |
| --- | --- |
| Recepción de una orden de compra | Entrada: una serie por unidad recibida |
| Nota de ingreso a mano | Entrada |
| Factura o boleta | Salida |
| Guía de remisión de venta | Salida |
| Nota de crédito por devolución | Vuelve al stock |
| Nota de salida a mano | Salida |

Las series se escriben separadas por comas. contabb controla que:

- la cantidad sea igual al número de series;
- una serie no entre si ya está en stock;
- una serie solo salga si está en stock.

La factura y la guía de una misma venta pueden llevar la misma serie.

Un comprobante o guía se puede guardar en borrador sin series, pero **no se emite** sin ellas. Una factura que cita guías no las necesita: las llevan las guías.

**Inventarios → Números de serie** busca por producto o por serie. Muestra el estado de cada serie (en stock o fuera), su entrada y su último movimiento con el cliente o proveedor. Al buscar una serie se ven todos sus movimientos.

## Existencias y kardex

**Inventarios → Existencias** muestra, a una fecha, el stock de cada bien, su costo unitario y su valor, en todos los almacenes o en uno, con el detalle por almacén y lote. Se puede ver **solo lo que está bajo el stock mínimo**.

**Inventarios → Kardex** muestra, para un bien y un rango de fechas, el saldo inicial, cada entrada y salida con su cantidad, costo unitario y total, y el saldo después de cada una. Una salida que deja el stock **negativo** aparece en rojo: revise si falta registrar una entrada.

Con el **promedio ponderado**, cada entrada recalcula el costo promedio y las salidas salen a ese costo. Con **PEPS**, las salidas toman primero el costo de las entradas más antiguas.

## Tomas de inventario

En **Inventarios → Tomas de inventario**:

1. **Abra una toma** con la fecha y el almacén: toma el stock del sistema a esa fecha. Imprima la hoja de conteo si la necesita.
2. Registre lo **contado** de cada bien y lote. Puede agregar los que no estaban en la lista. Lo que deje en blanco no se ajusta.
3. **Cierre la toma**: las diferencias se registran como ajustes (operación 28), una entrada por los sobrantes y una salida por los faltantes.

Anular una toma cerrada anula también sus ajustes.

## Costeo del mes

**Inventarios → Costeo del mes** (con un mes elegido en el periodo) calcula el asiento del mes con el costo que el kardex dio a cada movimiento:

| Concepto | Debe | Haber |
| --- | --- | --- |
| Costo de ventas | Costo de ventas (69) de la categoría | Existencias (20) |
| Devoluciones de clientes | Existencias | Costo de ventas |
| Faltantes de inventario | Cuenta de faltantes | Existencias |
| Sobrantes de inventario | Existencias | Cuenta de sobrantes |
| Consumo en producción | Cuenta del consumo en producción | Existencias del material |
| Producción terminada | Existencias del producto (21) | Cuenta de la producción terminada (71) |
| Otras salidas (mermas, retiros…) | Cuenta de otras salidas | Existencias |

Las compras no van en este asiento: se contabilizan al registrar la factura, y la cuenta 60 con destino genera el cargo a la 20 y el abono a la 61.

**Contabilizar** genera el asiento con fecha del último día del mes en el subdiario configurado. Si después registra o corrige movimientos del mes, o de meses anteriores que cambian el costo, vuelva a contabilizar: el asiento se actualiza. Si falta alguna cuenta, la página indica cuál.

## Libros electrónicos 12.1 y 13.1

En **Inventarios → Existencias**, con un mes elegido, descargue:

- **PLE 13.1**: registro de inventario permanente valorizado;
- **PLE 12.1**: registro de inventario permanente en unidades físicas.

Cada bien empieza el mes con su saldo inicial (operación 16) y sigue con sus movimientos. Las unidades de medida se convierten a la tabla 6 de SUNAT (NIU → 07 unidades, KGM → 01 kilogramos…), y las demás van como 99. Valide los archivos con el validador del PLE antes de enviarlos.
