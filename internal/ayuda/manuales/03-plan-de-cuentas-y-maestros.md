# Plan de cuentas y datos maestros

El plan de cuentas, los anexos, las tablas generales, los centros de costo, las etiquetas analíticas y el tipo de cambio: la base sobre la que se registra todo.

## Plan de cuentas

En **Base de datos → Plan de cuentas** se listan las cuentas de la empresa. contabb trabaja con el **PCGE** (Plan Contable General Empresarial).

### Crear o modificar una cuenta

Pulse **Nueva cuenta** o el código de una cuenta. Además del código y la descripción, cada cuenta tiene reglas que contabb aplica al registrar:

- **Imputable**: solo las cuentas imputables reciben movimientos; las de mayor nivel agrupan.
- **Anexo obligatorio** y **tipo de anexo**: exige un cliente, proveedor u otro auxiliar en la línea.
- **Centro de costo**: exige el centro de costo en la línea.
- **Control por documento** y **fecha de vencimiento**: exige el tipo y número de documento (por ejemplo, las cuentas 12 y 42) y su vencimiento.
- **Cuentas automáticas** (cargo y abono): generan el destino. Por ejemplo, un gasto de la clase 6 lleva su destino a la clase 9 contra la 79, y una compra de la 60 su variación 20/61.
- **Nivel de saldo**: define cómo se presenta la cuenta en los reportes.

### Importar y exportar

- **Importar**: desde CSV, JSON o Excel, incluidas plantillas de plan de cuentas de otros sistemas.
- **Exportar**: descarga el plan para revisarlo o llevarlo a otra empresa.

## Anexos

En **Base de datos → Anexos** se registran los auxiliares: clientes (C), proveedores (P) y otros tipos definidos en las tablas generales.

- Al escribir un **RUC**, contabb valida el número y trae de SUNAT el nombre, la dirección y el ubigeo; con un **DNI**, el nombre desde RENIEC.
- Un anexo que no existe se puede registrar **desde el mismo comprobante**, sin salir del asiento.

## Tablas generales

En **Base de datos → Tablas generales** se mantienen los catálogos de la empresa:

- **Subdiarios**: agrupan los asientos (compras, ventas, caja, diario…) y numeran por subdiario y mes. Los subdiarios de compras y de ventas generan el registro correspondiente.
- **Monedas**: soles (MN) y dólares (US).
- **Tipos de documento**: con su código de SUNAT (tabla 10).
- **Centros de costo** y **tipos de anexo**.

## Centros de costo

En **Base de datos → Centros de costo** se definen los centros con jerarquía por código: `1` → `101` → `10101`.

- Cada centro puede tener su **destino propio** a la clase 9 contra la 79.
- En las cuentas con amarre por centro de costo (por defecto los gastos 62 a 66 y 68), el destino sale del centro de la línea o de su padre más cercano; si ninguno lo tiene, del amarre de la cuenta en el plan.
- El gasto de depreciación de un activo se puede **repartir entre varios centros** por porcentaje.

## Etiquetas analíticas

En **Base de datos → Etiquetas analíticas** se crean etiquetas libres agrupadas por **dimensión** (por ejemplo Proyecto, Régimen o Sede). Son de la licencia, así que sirven para todas sus empresas.

- Se asignan a activos, unidades inmobiliarias y letras (una etiqueta por dimensión).
- Un componente de una unidad toma la etiqueta de su unidad, salvo que tenga la suya.
- Los reportes de activos, la matriz inmobiliaria, el estado de gastos de depreciación y las letras se **filtran** por etiqueta, y algunos se **agrupan** por dimensión.

## Tipo de cambio

En **Contabilidad → Tipo de cambio** se registra el tipo de cambio diario de compra y venta. contabb lo puede **traer de SUNAT** para la fecha indicada.

Los comprobantes en dólares toman el tipo de cambio de la fecha según la **conversión** elegida (compra, venta o uno especial).
