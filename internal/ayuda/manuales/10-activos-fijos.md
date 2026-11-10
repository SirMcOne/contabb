# Activos fijos e inmuebles

Registrar activos, calcular la depreciación con libro NIIF y tributario, dar de baja, administrar inmuebles por unidad y obtener los reportes.

## Categorías

En **Activos fijos → Categorías** se definen los grupos de activos con sus cuentas: cuenta del activo (33 tangibles, 31 propiedades de inversión, 34 intangibles), depreciación acumulada (39x), gasto (68x) y, si se desea, cuentas propias de costo neto de enajenación (655) y de castigo. Cada categoría propone la vida útil NIIF y la tasa tributaria.

Lo que no se deprecia, como los **terrenos** o los intangibles de vida indefinida, lleva solo la cuenta del activo: deje en blanco las cuentas 39 y 68, con la vida útil y la tasa en cero y la clase tributaria **Terrenos**. Si luego un activo de esa categoría tuviera vida útil, tasa o depreciación inicial, se le pedirán sus cuentas 39 y 68.

## Registrar un activo

En **Activos fijos → Registro de activos → Nuevo activo**:

- Categoría, descripción, serie, marca, modelo, ubicación y fecha de inicio de uso.
- Costo y moneda.
- **Libro NIIF**: vida útil en meses y valor residual.
- **Libro tributario**: tasa anual, con el tope del art. 22 del Reglamento de la Ley del Impuesto a la Renta. Los intangibles se amortizan al 100 % en un ejercicio o en línea recta hasta en 10 años; los de vida indefinida no se amortizan.
- **Centros de costo**: uno o varios, con porcentaje, para repartir el gasto.
- **Etiquetas analíticas**, si se usan.

## Depreciación mensual

En **Activos fijos → Depreciación mensual**, con el mes elegido en la barra superior:

1. Revise el cálculo: contabb deprecia mes a mes con 4 decimales y nunca supera el costo menos el residual (el último cargo toma el remanente).
2. Registre el mes: se genera el asiento de la clase 68 contra la 39, repartido por centro de costo.

Un mes se puede **recalcular** mientras sea el último registrado. La página avisa si hay meses previos sin calcular.

### Aviso de causalidad

Si la empresa deprecia su cuota de una unidad en copropiedad sin participar en un contrato de alquiler vigente en el mes, la página muestra un **aviso** (no bloquea): la depreciación de un bien cedido gratuitamente a vinculadas puede ser observada.

## Bajas y retiros

- **Baja por venta o castigo**: genera el asiento que retira la depreciación acumulada (39) y lleva el costo neto a la 655 contra la cuenta del activo.
- **Retiro parcial**: sale una fracción del costo y de la depreciación, y el resto sigue depreciándose.

## Inmuebles y unidades

En **Activos fijos → Inmuebles y unidades** se organiza el patrimonio inmobiliario: **inmueble → nivel → unidad**. Cada unidad puede ser sección exclusiva, bien común o zona reservada, con numeración actual y anterior, partida registral, áreas en m² (inicial, ampliaciones, retiros y ventas) y alícuota.

- El **terreno**, la **edificación** y los **equipos** de cada unidad son activos del registro enlazados a ella.
- **Venta de una unidad**: se revisa antes de registrarse y genera el asiento que retira sus componentes y, si se elige, la parte de cada bien común según su alícuota.
- **Reclasificación** entre existencias (20/21), inversión (31) y uso propio (33) por transferencia, sin cortar la depreciación.
- **Matriz por nivel y sección**: áreas, valor histórico y depreciación (con el cargo del ejercicio y el retiro por venta en columnas separadas), validada en vertical y horizontal y exportable a CSV.

### Copropiedad entre empresas del grupo

El inmueble y sus unidades son de la licencia. Cada unidad tiene **cuotas por empresa**: propietaria con su porcentaje, o administradora.

- Un componente que registra una propietaria se crea en cada copropietaria con su parte del costo, así cada RUC deprecia y declara solo lo suyo.
- La administradora registra solo su equipamiento.
- Un retiro de área retira la parte correspondiente en los libros de cada copropietaria.
- Con depreciación ya registrada, las cuotas cambian solo por una **transferencia de cuota** (retiro en la vendedora y activos nuevos en la adquirente), que se puede anular.

## Reportes

- **Movimiento y PLE 7.1**: movimiento del periodo y el libro electrónico 7.1 anual.
- **Cuadro de movimiento** (roll-forward): saldo inicial, adiciones, retiros, depreciación y saldo final, agrupable por dimensión.
- **Diferencias NIC 12**: diferencias entre el libro NIIF y el tributario para el impuesto diferido.
- **Gastos de depreciación**: por centro de costo (con subtotales de la jerarquía), cuenta y categoría.

Todos se filtran por etiqueta y se exportan a Excel (CSV).
