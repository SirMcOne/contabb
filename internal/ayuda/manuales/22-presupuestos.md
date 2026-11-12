# Presupuestos

El menú **Presupuestos** guarda lo que la empresa espera gastar e ingresar en el año, por **cuenta**, **centro de costo** y **mes**, y lo compara con lo contabilizado.

## Permisos

- **presupuestos**: crear presupuestos, cambiar los borradores y ver la ejecución.
- **presupuestos_aprobar**: aprobar y reabrir.

## Versiones y aprobación

Cada año puede tener varios presupuestos en **borrador**: la propuesta, una revisión, un escenario pesimista. Solo uno está **aprobado**, y es el que la ejecución usa por defecto.

- Al aprobar uno, el aprobado anterior del mismo año vuelve a borrador.
- Un presupuesto aprobado no se cambia. Para corregirlo, **reábralo**, o cree una revisión que lo copie y apruébela.

## Crear un presupuesto

En **Presupuestos**, indique el año y el nombre, y de dónde parte:

| Partir de | Qué trae |
| --- | --- |
| En blanco | Nada: las líneas se escriben o se importan |
| Lo contabilizado en un año | Los gastos (6) e ingresos (7) de cada mes de ese año, por cuenta y centro de costo |
| Otro presupuesto | Sus líneas, por ejemplo para una revisión |

El **ajuste** sube o baja todos los importes en un porcentaje: 5 para la inflación esperada, −10 para un recorte.

## Las líneas

Cada fila es una cuenta imputable con un centro de costo (o ninguno, para toda la empresa) y su importe de cada mes. Los gastos y los ingresos se escriben en positivo.

En una fila nueva puede escribir solo el **importe anual**: se reparte en doce partes iguales, y los céntimos que sobran van a diciembre.

**Importar líneas** acepta una línea por cuenta y centro de costo, separada por punto y coma, comas o tabulaciones:

- `cuenta;centro;enero;…;diciembre`;
- `cuenta;centro;anual`, para repartirlo en partes iguales.

Las filas que ya existían con esa cuenta y centro se reemplazan. Si una línea tiene errores, no se importa nada.

## Ejecución presupuestal

**Presupuestos → Ejecución presupuestal** compara el presupuesto con los asientos vigentes del año en los meses elegidos:

- **Gastos**: los cargos menos los abonos de la cuenta.
- **Ingresos (7)**: los abonos menos los cargos.
- **La 79 no se cuenta**: solo traslada los gastos a la clase 9.

Por cada cuenta se muestran el presupuesto, lo ejecutado, la variación y el porcentaje ejecutado. Se marcan:

- los gastos que superan su presupuesto;
- los ingresos que no lo alcanzan;
- las cuentas de gastos o ingresos con movimientos pero **sin presupuesto**.

El filtro de **centro de costo** incluye a sus centros hijos (por ejemplo, el 1 incluye al 101 y al 10101). Con **Por centro de costo**, cada centro va en su fila; sin marcarlo, los centros se suman por cuenta.

Los importes van en soles, con el tipo de cambio de cada asiento.
