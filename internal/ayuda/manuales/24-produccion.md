# Producción

El menú **Producción** registra lo que la empresa elabora:

- las **recetas**: los materiales y los costos de conversión de cada producto;
- las **órdenes de producción**: sacan los materiales del almacén e ingresan el producto terminado a su costo real.

Sirve para un tostador de café, una panadería, una confección o una planta de envasado. Requiere el permiso **produccion** y que la empresa lleve **inventarios**.

## Puesta en marcha

1. Los materiales y los productos terminados son productos **inventariables** del catálogo. Asígneles una categoría con su cuenta de existencias: materias primas (24), envases (25), productos terminados (21).
2. En **Inventarios → Configuración**, indique:
   - la **cuenta del consumo en producción**, por ejemplo 612101, cargada con los materiales que salen a producción;
   - la **cuenta de la producción terminada**, por ejemplo 711101, abonada con el costo de lo producido.
3. Tenga un almacén para los materiales y otro para los productos terminados, o use el mismo.

Los productos que se controlan por número de serie no se manejan en producción.

Un **plato** o una bebida que se vende en el punto de venta sin guardarse en el almacén (un bien no inventariable) también puede tener receta.
Esa receta no lleva órdenes de producción: sus materiales salen del inventario con las ventas, al cerrar el turno de caja (ver el manual del
punto de venta).

## Recetas

Una receta dice cuánto **rinde un lote** y qué lleva:

- **Materiales por lote**: cada producto con su cantidad y su **merma**, el porcentaje que se pierde en el proceso. Con 5 % de merma, la orden pide la cantidad de la receta entre 0.95.
- **Mano de obra por lote** y **costos indirectos por lote**: la energía, la depreciación de las máquinas o la supervisión, prorrateadas.

Un producto puede tener varias recetas con distinto nombre, por ejemplo «Principal» y «Alternativa».

Al abrir una receta guardada se ve su **costo estándar**: los materiales al costo promedio de hoy, más la conversión, y el costo por unidad.

## Órdenes de producción

### Planificar

En **Producción → Órdenes de producción**, elija:

- la receta;
- la cantidad a producir;
- la fecha;
- el almacén de los materiales y el del producto terminado.

La orden calcula cuánto de cada material debe usarse, según la receta, la cantidad y la merma.

### Terminar

Al terminar, indique:

- la **cantidad producida**;
- lo **usado** de cada material, solo si difiere de la receta;
- la fecha de término;
- el lote y el vencimiento, si el producto se controla por lotes.

contabb registra dos movimientos de inventario con el documento OP y el número de la orden:

| Movimiento | Qué hace |
| --- | --- |
| Salida a producción (10) | Los materiales usados salen de su almacén a su costo promedio |
| Entrada de producción (19) | El producto ingresa a su almacén al costo de los materiales, más la mano de obra y los indirectos de la receta en proporción a lo producido |

La orden muestra el costo de los materiales, el de conversión, el total y el **costo unitario**.

### Contabilidad

El **costeo mensual** de inventarios incluye la producción del mes:

- **Consumo en producción**: cargo a la cuenta de consumo y abono a las existencias de cada material.
- **Producción terminada**: cargo a las existencias del producto terminado y abono a la cuenta de producción terminada.

La mano de obra y los costos indirectos se contabilizan donde se registraron (planilla, compras); la orden solo los incorpora al costo del producto.

### Recalcular y anular

- **Recalcular costo**: si después de terminar la orden cambió el costo de sus materiales (una compra registrada tarde, una corrección), actualiza el costo del producto ingresado.
- **Anular orden**: una orden terminada anula también su salida de materiales y su ingreso de producto.
