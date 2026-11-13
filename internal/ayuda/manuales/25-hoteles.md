# Hotel

El menú **Hotel** lleva la operación de un establecimiento de hospedaje: hotel, hostal, apart-hotel o albergue. En esta primera etapa
incluye:

- los **tipos de habitación**, las **habitaciones** y las **tarifas por temporada**;
- las **reservas**, con el **calendario** de habitaciones y la disponibilidad por tipo.

El check-in con el registro de huéspedes, la cuenta de la habitación, los consumos cargados desde el punto de venta y el check-out con su
comprobante llegan en las etapas siguientes.

Requiere el permiso **hotel** para las reservas y el calendario, y **hotel_config** para la configuración. El permiso **hotel_sobreventa**
deja reservar aunque un tipo de habitación no tenga disponibilidad.

## Configuración

En **Hotel → Configuración**:

1. Indique la **hora de check-in** y de **check-out**, y el **producto del alojamiento**: un servicio del catálogo con el que se facturarán
   las noches.
2. Indique en cuántos días debe confirmarse una **reserva tentativa**; si no se confirma, se cancela sola (0: nunca).
3. Cree los **tipos de habitación**: código, descripción, cuántos adultos y niños admite, camas y la **tarifa base** por noche, con IGV. Un
   tipo puede tener su propio producto de alojamiento.
4. Cree las **habitaciones**: número, piso y tipo. Una habitación se puede **bloquear** entre dos fechas con su motivo (mantenimiento,
   pintura): esos días no se reserva y el calendario la muestra rayada.
5. Si sus precios cambian por temporada o por día de la semana, cree las **tarifas**: tipo, nombre, desde, hasta, días de la semana, precio
   por noche con IGV y estancia mínima.

### Cómo se calcula el precio

Cada noche de una estadía toma la tarifa más específica que la cubre: la de temporada más corta (si empatan, la más barata), siempre que la
estancia cumpla su mínimo de noches. Si ninguna la cubre, toma la tarifa base del tipo.

Por ejemplo, con una tarifa «Fin de semana» de viernes y sábado a S/ 180 con dos noches mínimo y una tarifa base de S/ 150, una estadía de
jueves a domingo cuesta 150 + 180 + 180 = S/ 510, un promedio de S/ 170 por noche. Una sola noche de viernes cuesta S/ 150, porque no cumple el
mínimo.

## Reservas

En **Hotel → Reservas** (o **Nueva reserva** en el calendario):

- **Cliente**: al escribir un DNI o RUC se completan el nombre y el correo, del cliente registrado o de RENIEC o SUNAT. Para un extranjero,
  escriba el pasaporte y el nombre.
- **Llegada** y **salida**: la reserva toma las noches entre ambas (la de salida no se cuenta).
- **Canal**: directo, teléfono, correo, web, agencia u otro.
- **Habitaciones**: una o varias (un grupo), cada una con su tipo, adultos, niños y el precio por noche. Al elegir el tipo se muestra el
  precio sugerido por las tarifas; si lo deja en blanco, la reserva lo toma. La **habitación** puede asignarse al reservar o después: mientras
  no tenga, la reserva descuenta la disponibilidad del tipo.

contabb no deja:

- reservar una habitación que otra reserva ya tiene en esas noches, ni una habitación bloqueada;
- reservar más habitaciones de un tipo de las que quedan libres alguna noche, salvo con el permiso **hotel_sobreventa**;
- reservar más huéspedes de los que admite el tipo.

### Estados

| Estado | Qué significa |
| --- | --- |
| Tentativa | Recién creada; ocupa la habitación y se cancela sola si no se confirma en los días de la configuración |
| Confirmada | El cliente confirmó |
| En casa | El huésped ya hizo el check-in (próxima etapa) |
| Salida | El huésped ya se fue (próxima etapa) |
| Cancelada | Se canceló con su motivo, o venció sin confirmarse |
| No se presentó | El huésped no llegó (próxima etapa) |

Una reserva tentativa o confirmada se puede cambiar: fechas, habitaciones y precios. Al cambiarla, solo lo que agrega necesita
disponibilidad. **Confirmar** pasa una tentativa a confirmada; **Cancelar** pide el motivo.

## Calendario

**Hotel → Calendario** muestra las habitaciones en filas y los días en columnas:

- arriba, por cada tipo, cuántas habitaciones quedan **libres** cada noche; en rojo, el tipo está lleno o sobrevendido;
- cada reserva es una franja con el nombre del cliente desde su llegada; las tentativas en un color y las confirmadas en otro;
- las habitaciones bloqueadas aparecen rayadas;
- un clic en un día libre de una habitación abre una reserva para ella desde ese día.

Debajo se listan las **reservas sin habitación asignada** de esos días, para asignarlas. Se puede ver 7, 14, 21 o 31 días y moverse con
**Anterior** y **Siguiente**.
