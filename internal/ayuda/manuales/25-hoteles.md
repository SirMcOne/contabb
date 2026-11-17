# Hotel

El menú **Hotel** lleva la operación de un establecimiento de hospedaje: hotel, hostal, apart-hotel o albergue:

- los **tipos de habitación**, las **habitaciones** y las **tarifas por temporada**;
- las **reservas**, con el **calendario** de habitaciones y la disponibilidad por tipo, las **reservas por internet** desde la página
  pública del hotel y los **calendarios iCal** de Airbnb, Booking.com y otras OTA;
- la **recepción**: check-in con el **registro de huéspedes**, las habitaciones en casa, la **cuenta de la habitación** y el **cierre del
  día**, que carga cada noche;
- los **adelantos** de las reservas y estadías, y el **check-out**: la boleta o factura de cada folio, cobrada en la caja de la recepción o
  dejada al crédito de la empresa;
- los **consumos del restaurante, el bar o el minibar** cargados a la habitación desde el punto de venta, con su vale de cargo;
- el **tablero de limpieza** para el ama de llaves;
- los **reportes**: ocupación con tarifa promedio y RevPAR, ingresos por concepto, registro de huéspedes y estadística mensual de arribos
  y pernoctaciones.

Requiere el permiso **hotel** para las reservas, la recepción y el check-out, y **hotel_config** para la configuración. El permiso **hotel_sobreventa**
deja reservar (o hacer el check-in sin reserva) aunque un tipo de habitación no tenga disponibilidad, **hotel_anular** anular cargos de
la cuenta de una habitación, **hotel_limpieza** usar el tablero de limpieza y **hotel_reportes** ver los reportes.

## Configuración

En **Hotel → Configuración**:

1. Indique la **hora de check-in** y de **check-out**, y el **producto del alojamiento**: un servicio del catálogo con el que se facturarán
   las noches.
2. Indique en cuántos días debe confirmarse una **reserva tentativa**; si no se confirma, se cancela sola (0: nunca). Y la **política de
   edades**: desde qué edad un menor es **niño** (antes es **infante**) y desde cuál cuenta como **adulto** (por defecto 3 y 12 años), y si
   el infante ocupa una plaza del aforo. Y la **política del rack**, para las reservas sin plan tarifario: hasta cuántos días antes de la
   llegada se cancela gratis, la **penalidad** después (en noches o en porcentaje de la estadía) y el **adelanto** que se pide para confirmar
   (porcentaje de la estadía; 0: ninguno).
3. Elija la **caja de la recepción**: una caja del punto de venta (Punto de venta → Configuración) con sus series de boleta y factura y su
   cuenta de efectivo. Los adelantos y el check-out se cobran en su turno abierto, y al cerrarlo se registran como en cualquier caja. Para
   cobrar, abra un turno en esa caja cada día.
   Indique también el **producto de anticipo**: un servicio activo, gravado con el IGV, cuya **cuenta de ventas** es la de **anticipos**
   de Facturación → Configuración (por ejemplo 122101). Sin él no se cobran adelantos. Y el **producto de penalidad**, un servicio gravado
   con su cuenta de ingresos, para la penalidad que se retiene al cancelar una reserva.
4. Cree los **tipos de habitación**: código, descripción, cuántos adultos y niños admite, camas y la **tarifa base** por noche, con IGV. Un
   tipo puede tener su propio producto de alojamiento. Para la estadística de MINCETUR, indique su **clase** (simple, doble y matrimonial,
   suite, triple, bungaló u otra), si es **sin baño propio** y sus **plazas-cama** (una cama matrimonial, queen o king cuenta dos; una de 1 o
   1½ plazas, una; vacío: adultos más niños). Los adultos y niños del tipo son su **ocupación base**, incluida en la tarifa; indique
   cuántos **adicionales** admite (camas extra), el **aforo máximo**, las **cunas** y el precio por noche, con IGV, de un adulto adicional,
   un niño adicional y un infante.
5. Cree las **habitaciones**: número, piso y tipo. Una habitación se puede **bloquear** entre dos fechas con su motivo (mantenimiento,
   pintura): esos días no se reserva y el calendario la muestra rayada.
6. Si sus precios cambian por temporada o por día de la semana, cree las **tarifas**: tipo, nombre, desde, hasta, días de la semana, precio
   por noche con IGV y estancia mínima. Una temporada puede tener sus propios precios de adulto, niño e infante adicional (en blanco, los
   del tipo).
7. Cree los **planes tarifarios** que venda además del rack (la tarifa normal, en soles): código, nombre, **moneda** y cómo se derivan del rack (un porcentaje,
   como −10 % para el no reembolsable, y un importe por noche, como +25 con desayuno), qué incluyen y su política: días de cancelación
   gratuita o **no reembolsable**, penalidad y adelanto para confirmar. Un plan puede tener **temporadas propias**: al crear una tarifa, elija
   el plan. Un plan **en dólares** (para agencias y canales internacionales, a precio fijo) no se deriva del rack: sus noches salen solo de
   sus temporadas, en dólares, con los precios en dólares de sus adicionales; una noche sin temporada no se vende en ese plan. Un plan con
   temporadas no cambia de moneda.
8. Cree los **paquetes** que venda: alojamiento con productos del catálogo bajo un precio único (paquete romántico, fin de semana
   familiar). Cada **componente** es un producto con su cantidad, **por noche** o **por estadía**, y **por habitación, adulto, niño o
   huésped**; indique si es **alimentación** y su **centro de costo** (el departamento: alimentos y bebidas, spa). El paquete puede fijar un
   plan tarifario (su precio de habitación y su política) y un **precio por noche** con IGV para la ocupación base.
9. Cree las **promociones**: **código promocional** (vale cuando la reserva trae el código), **reserva anticipada** (reservando al menos
   tantos días antes), **última hora** (reservando hasta tantos días antes), con su porcentaje; o **estancia larga** («quédese 4, pague 3»).
   Cada una tiene su ventana de reserva y de llegada, los tipos y planes donde vale (ninguno: todos), un **cupo** de habitaciones y si es
   **acumulable**.
10. Cree las **restricciones de venta** que necesite: por tipo (o para todos) y entre dos fechas, **cerrado a la venta** (ninguna noche de
   esos días se vende), **sin llegadas** (CTA), **sin salidas** (CTD), y la estancia **mínima** y **máxima** de una llegada en esos días.

### Tipo de cambio del hotel

El hotel usa el **tipo de cambio comercial** de la empresa (soles por dólar), el mismo de las cajas del punto de venta, que solo sirve para
convertir ante el huésped:

- una tarifa en dólares facturada en soles se multiplica por la **venta**;
- un importe en soles que se cobra en dólares se divide por la **compra**.

En **Configuración → Tipo de cambio comercial** (en el hotel o en el punto de venta: es el mismo dato) se fija la compra y la venta de un
día. Un día sin tipo fijado toma el de SUNAT con los **márgenes** de la empresa: la compra de SUNAT menos el margen de compra y la venta de SUNAT más el margen de venta,
redondeados a tres decimales. Los asientos, el registro de ventas y el IGV usan siempre el tipo de cambio de SUNAT.

### Cómo se calcula el precio

Los precios del hotel se publican con IGV. Si la empresa tiene una tasa especial del IGV (vea el manual **Facturación electrónica**), cada
noche y cada cargo se separan con la tasa de su fecha, así que el precio con IGV se conserva. Si la tasa cambia entre la noche y el
check-out, el comprobante se calcula con la tasa del día en que se emite y su total puede variar unos céntimos o más.

Cada noche de una estadía toma la tarifa más específica que la cubre: la de temporada más corta (si empatan, la más barata), siempre que la
estancia cumpla su mínimo de noches. Si ninguna la cubre, toma la tarifa base del tipo.

Por ejemplo, con una tarifa «Fin de semana» de viernes y sábado a S/ 180 con dos noches mínimo y una tarifa base de S/ 150, una estadía de
jueves a domingo cuesta 150 + 180 + 180 = S/ 510, un promedio de S/ 170 por noche. Una sola noche de viernes cuesta S/ 150, porque no cumple el
mínimo.

En un **plan tarifario**, cada noche es la del rack (temporada o tarifa base, más los adicionales) con el ajuste del plan, redondeado al
céntimo: con −10 %, la estadía de jueves a domingo del ejemplo cuesta 135 + 162 + 162 = S/ 459. Si el plan tiene una temporada propia que
cubre la noche, la noche toma su precio sin ajuste. Un plan deriva siempre del rack, nunca de otro plan, para que el redondeo no se
acumule.

Un **paquete** suma a las noches sus componentes, al precio de venta del catálogo. Si tiene **precio por noche**, la estadía cuesta ese
precio por las noches (más los adicionales), y ese importe se **reparte** entre el alojamiento y los componentes en proporción a su precio
de venta individual (NIIF 15); el redondeo va al alojamiento. Por ejemplo, un paquete de S/ 300 por noche con dos desayunos de S/ 30 por
noche y un masaje de S/ 100 por estadía, en dos noches de S/ 200: las partes valen 400 + 120 + 100 = S/ 620, y los S/ 600 del paquete se
reparten 387.11 al alojamiento, 116.12 a los desayunos y 96.77 al masaje.

Las **promociones** que valen se descuentan de las noches (no de los componentes). Si varias valen, gana la de mayor descuento; las
acumulables se suman entre sí cuando juntas descuentan más. En una estancia larga, el valor de las noches gratis (las más baratas) se reparte
entre todas las noches, así cada noche se factura con su precio: el descuento reduce la base imponible del alojamiento, no es una operación
gratuita. Las promociones no valen con un precio escrito a mano ni en un paquete de precio propio. Un cupo se libera al cancelarse la
reserva.

## Reservas

En **Hotel → Reservas** (o **Nueva reserva** en el calendario):

- **Cliente**: al escribir un DNI o RUC se completan el nombre y el correo, del cliente registrado o de RENIEC o SUNAT. Para un extranjero,
  escriba el pasaporte y el nombre.
- **Llegada** y **salida**: la reserva toma las noches entre ambas (la de salida no se cuenta).
- **Canal**: directo, teléfono, correo, web, agencia, OTA u otro.
- **Moneda**: soles o dólares. Todas las habitaciones de la reserva usan planes de esa moneda (el rack es en soles); su total, el adelanto
  que pide y la penalidad quedan en esa moneda. Un grupo que necesita las dos monedas se divide en dos reservas. Una reserva con adelantos no
  cambia de moneda.
- **Habitaciones**: una o varias (un grupo), cada una con su tipo, los adultos, las **edades de los menores** al llegar (separadas por comas)
  el **plan** (rack o uno de los planes tarifarios), el **paquete** si lo lleva y el precio por noche (con el paquete, incluye sus
  componentes). La reserva puede traer un **código promocional**. Un menor desde la edad de adulto cuenta como adulto. Los adultos llenan las plazas base de adulto; un niño puede
  ocupar sin costo una plaza de adulto libre y luego las de niño; los demás son **adicionales** (hasta los del tipo) y pagan su precio por
  noche, y los infantes el suyo. Al elegir el tipo se muestra el precio sugerido por las tarifas más los adicionales; si lo deja en blanco, la
  reserva lo toma. Cada noche queda con el **precio cotizado al guardar**: si después cambian las tarifas, la reserva no cambia, y el cierre
  del día carga ese precio. Un precio escrito a mano vale para todas las noches. Cada habitación queda también con la **política de su
  plan** al guardar (la reserva la muestra), aunque después cambie el plan; con un paquete, también sus componentes a su precio repartido, y
  las promociones que recibió. Una habitación con paquete se vende siempre a su cotización: al cambiar la reserva se vuelve a cotizar. La **habitación** puede asignarse al reservar o después: mientras
  no tenga, la reserva descuenta la disponibilidad del tipo.

contabb no deja:

- reservar una habitación que otra reserva ya tiene en esas noches, ni una habitación bloqueada;
- reservar más habitaciones de un tipo de las que quedan libres alguna noche, salvo con el permiso **hotel_sobreventa**;
- reservar más huéspedes de los que admite el tipo;
- vender contra una **restricción** de esos días (cerrado a la venta, sin llegadas o sin salidas, estancia mínima o máxima), salvo con el
  permiso **hotel_sobreventa**. Al elegir el tipo, el precio sugerido se marca y avisa la restricción. Una reserva ya hecha que se cambia sin
  tocar sus fechas ni agregar tipos no se revisa: la restricción vale para lo que se vende después.

### Estados

| Estado | Qué significa |
| --- | --- |
| Tentativa | Recién creada; ocupa la habitación y se cancela sola si no se confirma en los días de la configuración |
| Confirmada | El cliente confirmó |
| En casa | El huésped ya hizo el check-in |
| Salida | Todas sus habitaciones hicieron el check-out |
| Cancelada | Se canceló con su motivo, o venció sin confirmarse |
| No se presentó | No llegó: el cierre del día lo marca |

Una reserva tentativa o confirmada se puede cambiar: fechas, habitaciones y precios. Al cambiarla, solo lo que agrega necesita
disponibilidad. **Confirmar** pasa una tentativa a confirmada, si ya recibió el **adelanto** que pide la política de sus habitaciones;
**Cancelar** pide el motivo.

Al cancelar, contabb calcula la **penalidad de la política**: ninguna si se cancela hasta los días de cancelación gratuita antes de la
llegada; después, o siempre si el plan es no reembolsable, las noches o el porcentaje de la estadía de la política. Cuando la reserva no se
presenta, el cierre del día aplica la penalidad aunque la cancelación fuera gratuita. La reserva la muestra y se propone al liquidar los
adelantos.

## Calendario

**Hotel → Calendario** muestra las habitaciones en filas y los días en columnas:

- arriba, por cada tipo, cuántas habitaciones quedan **libres** cada noche; en rojo, el tipo está lleno o sobrevendido;
- cada reserva es una franja con el nombre del cliente desde su llegada; las tentativas en un color y las confirmadas en otro;
- las habitaciones bloqueadas aparecen rayadas;
- un clic en un día libre de una habitación abre una reserva para ella desde ese día.

Debajo se listan las **reservas sin habitación asignada** de esos días, para asignarlas. Se puede ver 7, 14, 21 o 31 días y moverse con
**Anterior** y **Siguiente**. Las estadías sin reserva también aparecen como franjas.

## Recepción

**Hotel → Recepción** muestra el día:

- las **llegadas pendientes**: las habitaciones de las reservas que llegan hoy (o antes y aún no se presentan), con su botón **Check-in**;
- las habitaciones **en casa**, con el titular, quién paga, las fechas y lo que suma su cuenta;
- las **salidas** previstas para hoy;
- el **cierre del día**.

### Check-in

Desde la llegada de una reserva o con **Check-in sin reserva**:

1. Elija la **habitación**: la asignada en la reserva o una libre del mismo tipo. Solo se aceptan habitaciones **limpias**: no se puede usar
   una sucia o por inspeccionar (márquela limpia en el tablero de limpieza), ocupada, bloqueada, en mantenimiento, ni una que otra reserva
   tiene esas noches.
2. Sin reserva, indique la **salida prevista**, el **precio** por noche (vacío: según tarifa) y, si no paga el huésped, el RUC o DNI y el
   nombre de **quien paga** (una empresa, por ejemplo). Sin reserva también se revisa que quede una habitación libre del tipo, salvo con
   **hotel_sobreventa**.
3. Registre a los **huéspedes**, el titular primero: tipo y número de documento, nombres y apellidos, nacionalidad y país de residencia,
   y lo demás que pida (nacimiento, sexo, contacto, procedencia, profesión, motivo del viaje). El país de residencia, la **procedencia**
   (la región, para quien reside en el Perú) y el **motivo del viaje** sugieren los valores de la estadística de MINCETUR. Para un
   extranjero no domiciliado, anote la **tarjeta andina** y la **fecha de ingreso al país** (la de su control migratorio). Un documento ya registrado completa la ficha; un DNI nuevo trae el nombre de RENIEC.
   El DNI se registra como nacionalidad peruana y residencia en el Perú si no se indica otra.

Los huéspedes deben caber en la habitación según su edad a la llegada (con su fecha de nacimiento; sin ella, cuentan como adultos). En una
estadía sin reserva y sin precio, el precio suma los adicionales.

El check-in abre la **estadía** (E-000001…), deja la reserva **en casa** y asigna la habitación. Con una reserva, paga el cliente de la
reserva al precio pactado.

### La cuenta de la habitación

La estadía muestra a sus huéspedes y la **cuenta** (folio): cada noche y cada cargo, con su fecha, concepto, folio (A o B) y la **orden de
venta** que lo respalda. Cada cargo es una orden de venta del cliente que paga: al salir, la cuenta se factura en una boleta o factura (ver
Check-out). Los consumos del punto de venta llegan solos a la cuenta (ver Cargo a habitación).

- **Agregar un cargo**: un producto o servicio del catálogo (lavandería, traslado, minibar), la cantidad y, si no es el del catálogo, el
  precio con IGV. El folio B sirve para separar lo que paga otro (por ejemplo, la empresa paga el alojamiento y el huésped sus consumos).
- **Anular un cargo** pide el permiso **hotel_anular** y el motivo; su orden de venta queda anulada.
- **Pasar al folio A o B**: un cargo sin facturar cambia de folio (por ejemplo, para dejar solo las noches en el folio que se exporta).
- **Corregir los datos de un huésped**: nacionalidad, país de residencia, procedencia, motivo del viaje, tarjeta andina y fecha de ingreso al
  país, que usan la estadística mensual y la exportación.

### Cierre del día

El cierre del día (auditoría nocturna) se hace una vez por día:

- carga la **noche** de ese día a cada habitación en casa, al precio de su estadía, con el producto del alojamiento de su tipo o de la
  configuración;
- marca **No se presentó** a las reservas que debían llegar ese día o antes y no hicieron el check-in;
- deja **sucias** las habitaciones ocupadas que estaban limpias, para que se arreglen al día siguiente.

Un día se cierra una sola vez y una noche nunca se carga dos veces. La recepción propone el día siguiente al último cerrado.


Con el cierre, una estadía con paquete recibe también sus **componentes**: los de cada noche con su noche, y los de la estadía con la
primera noche cargada. Cada componente es una **línea propia** del folio y del comprobante, con su producto (su cuenta de ventas y su IGV),
su precio repartido y su centro de costo. Una noche con promoción lleva el descuento en su descripción.

Una noche de una reserva en dólares se carga en **soles** a la venta del tipo de cambio del hotel de ese día. El cargo guarda el importe en
dólares y el tipo de cambio, y su descripción los muestra (por ejemplo, «US$ 100.00 a 3.800»). Si el folio se factura en dólares, la noche
vuelve a su precio en dólares (ver Check-out).

Los adelantos y el check-out se pueden **pagar en soles o en dólares** (efectivo, tarjeta o transferencia) en la caja de la recepción, como en
el punto de venta: en un comprobante en soles los dólares valen la compra del tipo de cambio comercial; en uno en dólares, los soles valen la
venta. El vuelto sale en la moneda que elija el recepcionista.
## Cargo a habitación

Una caja del punto de venta (restaurante, bar, minibar) puede cargar sus ventas a la cuenta de una habitación en casa. Márquela en **Punto de
venta → Configuración → Cajas** con **Carga consumos a las habitaciones del hotel**.

En la pantalla de venta, elija **Cargo a habitación** en lugar de boleta o factura, la **habitación** (se ven las que están en casa, con su
titular) y el **folio**: A, quien paga la estadía, o B, el huésped. Al registrar:

- la venta queda como una **orden de venta** del cliente del folio, con sus productos, su área y su almacén, y entra a la cuenta de la
  habitación como **consumo** del día;
- **no se cobra** ni se emite comprobante: el turno la muestra como **cargo a habitación**, fuera del efectivo esperado, y el cierre no la
  canjea ni registra cobro;
- el botón **Imprimir ticket** imprime el **vale de cargo**: la habitación, la estadía, el huésped, el folio, el detalle y el total, con la línea
  para la **firma del huésped**;
- el stock se trata como en una nota de venta.

El consumo se factura en el check-out junto con el resto del folio. Si la habitación ya hizo el check-out, la caja no la ofrece; si el check-out
ocurre mientras se registra el consumo, el check-out se detiene y pide hacerlo de nuevo para facturar el consumo nuevo.

## Limpieza

**Hotel → Limpieza** es el tablero del ama de llaves: las habitaciones activas en columnas por estado (**sucia**, **por inspeccionar**, **limpia**
y **en mantenimiento**). Cada habitación muestra su tipo y piso, si está **ocupada** y por quién, si **sale hoy**, si **llega hoy** una reserva
asignada a ella, si está **bloqueada**, la **camarera** a cargo, una **nota** (toallas, cama extra) y la hora del último cambio de estado.

Con los botones de cada habitación se cambia su estado; **Guardar** cambia solo la camarera o la nota. El check-out y el cierre del día dejan
las habitaciones sucias, y el check-in solo acepta habitaciones limpias, así que el flujo habitual es: sucia → por inspeccionar → limpia. Una
habitación en mantenimiento no se usa hasta que se marque limpia.

## Adelantos

Una reserva o una estadía puede recibir **adelantos** (la garantía o el pago anticipado): en **Adelantos → Cobrar un adelanto**, la
**moneda**, el importe, el medio de pago y su referencia. Se cobran en el turno abierto de la caja de la recepción, a nombre del cliente de la
reserva o de quien paga la estadía, y cuentan en el arqueo de ese turno.

El adelanto va por defecto en la **moneda de la reserva** (la de una estadía sin reserva, en soles) y su comprobante sale en esa moneda; se
puede cobrar en la otra si el cliente lo pide. El importe va en la moneda del adelanto; con un medio en la otra moneda, indique lo
**entregado** (sin indicarlo, se cobra lo que cubre el importe al tipo de cambio comercial). El adelanto que pide la política para confirmar
la reserva se compara en la moneda de la reserva: los adelantos en la otra moneda cuentan al tipo de cambio del hotel de hoy (los dólares a
la compra, los soles a la venta).

En el hospedaje el IGV nace al cobrar, incluso si el pago es un depósito o una garantía. Por eso cada adelanto sale con su **comprobante de
anticipo**: una **factura** si el cliente tiene RUC (con su dirección) o una **boleta** si no, del producto de anticipo, con la serie de la
caja de la recepción y enviado como diga la caja. La lista de adelantos muestra su número y lo imprime como ticket. Su asiento abona la
cuenta de anticipos con el cliente y el número del comprobante, y el cierre del turno registra el cobro como el de cualquier venta.

Como el IGV se redondea al céntimo, algunos importes no salen exactos en un comprobante (por ejemplo S/ 100.00 al 18 %): contabb lo dice y
propone los importes más cercanos (S/ 99.99 o S/ 100.01).

En el check-out, el comprobante del folio que aplica los adelantos los **deduce** como anticipo, citando su serie y número: su total ya
viene descontado y su asiento carga la cuenta de anticipos de cada uno, que queda en cero. Solo se deduce en un comprobante del **mismo tipo,
cliente y moneda**: la factura de anticipo de una empresa, en la factura de esa empresa; la boleta de un huésped, en su boleta. Si el tipo o
el cliente no coinciden, el check-out se detiene antes de emitir nada.

Si el comprobante del folio sale en la **otra moneda** que el adelanto, el check-out lo **libera** solo: emite la **nota de crédito**
(devolución total) de su comprobante de anticipo y ese dinero paga el comprobante del folio, como si el cliente lo entregara en la caja (los
dólares a la compra del tipo de cambio comercial en un comprobante en soles; los soles a la venta en uno en dólares). En la caja queda la
devolución como retiro y el pago como cobro, así que el dinero del cajón no se mueve; si el adelanto vale más que el comprobante, la
diferencia se entrega como **vuelto**, en la moneda que elija el recepcionista. Al cerrar el turno, la devolución se contabiliza contra la
nota de crédito y el cobro contra el comprobante, cada uno con su diferencia de cambio. La nota necesita la serie de nota de crédito del tipo
del adelanto (BC…, FC…).

Los adelantos cobrados antes de esta versión no tienen comprobante: siguen como antes (anticipo con el tipo de documento AN al cerrar el
turno) y en el check-out se descuentan de lo que se cobra. Un adelanto con IGV no se deduce en un comprobante de exportación: aplíquelo en el
otro folio o devuélvalo.

### Cancelación con penalidad y devolución

En una reserva **cancelada** o que **no se presentó** con adelantos por aplicar, **Liquidar los adelantos** pide la **penalidad que se
retiene** (con IGV, de 0 al total de los adelantos; se propone la de la política, hasta los adelantos) y cómo se devuelve el resto:

- La penalidad se factura con el **producto de penalidad** en un comprobante del mismo tipo y cliente que los adelantos, que los **deduce**
  como anticipo: suma cero, porque ya se pagó con ellos. Su asiento pasa ese importe de la cuenta de anticipos al ingreso.
- Lo que no se retiene se devuelve con una **nota de crédito** de cada comprobante de anticipo (devolución total o disminución del valor),
  con la serie de nota de crédito de su tipo (BC…, FC…), que saca el importe de la cuenta de anticipos. Una nota en dólares lleva el tipo de
  cambio de su adelanto, así que lo revierte a sus mismos soles.
- En **efectivo**, la devolución sale del turno abierto de la caja de la recepción como un retiro del cajón de la moneda de la nota (soles o
  dólares), y al cerrar el turno se contabiliza: la cuenta por cobrar de la nota contra la cuenta de efectivo de esa moneda, con la
  **diferencia de cambio** entre el tipo de cambio de la nota y el de SUNAT del día. Por **transferencia**, contabb lo avisa para registrar el
  pago en Tesorería.
- La penalidad se retiene de adelantos de **una sola moneda** y se factura en esa moneda. Si la reserva tiene adelantos en soles y en dólares,
  se liquidan sin penalidad y la penalidad se cobra aparte.

Los adelantos sin comprobante (de antes de esta versión) se liquidan a mano.

## Check-out

Con **Check-out** en la recepción o en la estadía:

1. Las **noches aún no cargadas** (si el cierre del día no se hizo) se muestran y se cargan al facturar: cada noche desde la llegada hasta
   la víspera de hoy. Una noche anulada a propósito no se vuelve a cargar.
2. Cada **folio** con cargos sin facturar se factura aparte, en **un solo comprobante** con todas sus órdenes de venta. Indique el cliente: por
   defecto, el folio A va a quien paga la estadía y el folio B al titular. Con RUC sale **factura** (que necesita la dirección); si no,
   **boleta**. Al escribir un DNI o RUC se completan el nombre, la dirección y el correo.
3. Elija la **moneda del comprobante** de cada folio: por defecto, la de la reserva. En **dólares**, las noches de una reserva en dólares van a
   su precio en dólares y el resto de cargos (consumos, servicios, noches en soles) pasa de soles a la **compra** del tipo de cambio
   comercial, lo que el cliente pagaría en dólares; el comprobante lleva el tipo de cambio de SUNAT del día para su asiento, el registro de
   ventas y el IGV. El formulario muestra el total y el saldo en dólares como referencia; el del comprobante es el que vale.
4. Elija el folio donde se **aplican los adelantos**; el saldo por cobrar ya los descuenta (los de la otra moneda, al tipo de cambio
   comercial).
5. Indique lo que se cobra por cada **medio de pago**; lo que no se indique se cobra en efectivo en la moneda del comprobante. Con el permiso
   **pos_credito** (Crédito en el punto de venta) el saldo de un comprobante en soles puede quedar al **crédito** del cliente: necesita su
   línea de crédito en Ventas y CRM → Clientes y crédito, y el comprobante sale al crédito con su cuota según los días de la línea. Un
   comprobante en dólares se cobra al contado.

Los comprobantes salen con las series de la caja de la recepción y se envían a SUNAT (o solo se firman) como diga la caja. Si un comprobante no
se puede enviar, queda firmado o en borrador para reenviarlo desde Facturación, como en el punto de venta. Luego la estadía se cierra, la
habitación queda **sucia** y la reserva pasa a **Salida** cuando todas sus habitaciones salieron. La cuenta muestra el comprobante de cada cargo.

Si un folio no se puede facturar (por ejemplo, falta la dirección de una factura o el cliente no tiene línea de crédito), el check-out se
detiene, la estadía sigue en casa y el comprobante de ese folio no se crea; los folios ya facturados quedan facturados. Un cargo facturado ya
no se anula en la cuenta: se anula su comprobante con una nota de crédito.

Tenga en cuenta:

- Las noches y consumos de una empresa con línea de crédito **usan su línea** mientras el huésped está en casa: son órdenes de venta por
  facturar.
- Si un grupo tiene un adelanto en la reserva, el primer check-out que lo aplique lo usa entero. Un adelanto que no se aplicó queda como
  anticipo del cliente; el check-out avisa cuánto queda.

### Exportación de hospedaje a no domiciliados

Los componentes de **alimentación** de un paquete pueden ir con el hospedaje exportado; los demás componentes llevan IGV y se pasan al otro
folio.

El hospedaje a un extranjero no domiciliado es una **exportación de servicios**, sin IGV (Ley del IGV, artículo 33 y Apéndice V), cuando su
permanencia no pasa de **60 días**. Marque en el folio **Exportación de servicios de hospedaje**:

- el comprobante va a nombre del **huésped**, con **pasaporte** u otro documento extranjero (no DNI ni carné de extranjería);
- el huésped debe tener registrada su **nacionalidad** (el país que emitió su pasaporte: «Estados Unidos» o «estadounidense»), su **país
  de residencia** (fuera del Perú) y su **fecha de ingreso al país**, y no llevar más de 60 días;
- el folio solo puede llevar **noches**: pase los consumos y servicios al otro folio, que se factura con IGV;
- sale siempre una **factura** (SUNAT no acepta la exportación de hospedaje en boleta), con la serie de facturas de la caja de la
  recepción, el tipo de operación **0202** y todas sus líneas como exportación, con los datos del huésped que pide SUNAT en cada línea
  (documento, país que lo emitió, nombre, país de residencia, ingreso al país, ingreso y salida del establecimiento, días de permanencia).
  El precio es el valor sin IGV de la tarifa. Se puede emitir en soles o en dólares (comprobado en el ambiente beta de SUNAT).

Se emite por el **envío directo a SUNAT** (con certificado); con NUBEFACT todavía no está disponible. La alimentación incluida también
puede calificar como exportación; contabb la deja con IGV, del lado seguro. Revise con su contador los requisitos vigentes y cómo se acredita
la condición de no domiciliado.

## Reservas por internet

El hotel puede recibir reservas en su **página pública**, sin que el huésped tenga usuario. Se configura en **Configuración del hotel →
Reservas por internet**:

- **Recibir reservas por internet** activa la página. Al guardar por primera vez, contabb le da una dirección propia, que se muestra arriba
  del formulario para enlazarla desde la web del hotel o las redes sociales.
- **Vender el rack en la web**, y en cada plan tarifario y paquete la casilla **Se vende en la web**: solo esas tarifas aparecen en la página.
  Los planes de agencias u OTA quedan fuera si no se marcan. Un plan en dólares se ve al buscar en dólares; el rack y los planes en soles, al
  buscar en soles.
- **Retención sin constancia**: los minutos (30 por defecto) que una reserva que pide adelanto retiene sus habitaciones mientras llega la
  constancia de pago.
- **Libro de reclamaciones virtual**: la dirección del libro del hotel (propio o de un proveedor). Es obligatorio para vender por internet:
  sin él la página no se activa. La página lo muestra al pie.
- **Cómo se paga el adelanto** (cuentas, CCI, Yape o Plin) y los **términos de la reserva**, que el huésped ve y acepta.

En la página, el huésped indica las fechas, la moneda, un código promocional si lo tiene y, por habitación (hasta 5), los adultos y la edad
de cada menor, que se clasifica como en recepción. Ve, para cada habitación, los tipos libres todas esas noches donde caben esas personas
y sin restricción de venta esos días, en cada tarifa que se vende en la web, con su **precio total con IGV**, el detalle por noche, lo que
incluye el plan o el paquete, la promoción que se aplica y la política de cancelación. Un precio en dólares muestra también su equivalente
en soles al tipo de cambio del hotel de hoy. El servidor calcula todos los precios: el navegador nunca los envía.

Elige una opción por habitación, escribe sus datos (documento, nombre, correo y teléfono) y acepta los términos y el tratamiento de sus
datos personales (Ley 29733). La reserva queda **tentativa**, en el canal **Web**, con las habitaciones por tipo (se asignan después en
recepción) y un **enlace privado** que contabb envía a su correo con la cuenta de correo de la empresa. Una conexión hace hasta 5 reservas
por hora, y un campo oculto detiene a los robots.

Si la reserva pide **adelanto** (según la política de sus tarifas), retiene sus habitaciones los minutos de la configuración. En su enlace
el huésped ve la reserva, el adelanto, cómo pagarlo y sube la **constancia** (imagen o PDF); con ella la reserva deja de estar retenida por
minutos y queda tentativa como cualquier otra (los días de la configuración). Si no llega a tiempo, la reserva se cancela sola («Venció sin
constancia de pago») y las habitaciones se liberan. Una reserva que no pide adelanto queda tentativa sin esa retención.

En la reserva, la recepción ve el enlace del huésped y las **constancias de pago**: abre el archivo y la **acepta** o la **rechaza** con un
motivo, que el huésped ve en su enlace. Al aceptarla, cobre el adelanto en **Adelantos → Cobrar un adelanto** (medio transferencia, con el
número de operación), que emite su comprobante de anticipo como siempre, y confirme la reserva.

## Calendarios de las OTA (iCal)

Airbnb, Booking.com y otras OTA comparten la ocupación de cada anuncio con un **calendario iCal**: una dirección que cada sistema lee del
otro. En **Configuración del hotel → Calendarios de las OTA** se enlaza cada anuncio con **una habitación**:

1. **Enlazar un anuncio de una OTA**: elija la habitación, escriba el canal (Airbnb, Booking.com) y pegue el **calendario de la OTA** (en la
   OTA, «exportar calendario»; empieza con https://). Sin él, contabb solo le da el suyo.
2. Al guardar, la tabla muestra el **calendario de contabb** de la habitación: cópielo en la OTA («importar calendario»).

Una habitación puede tener un calendario por OTA. Cada uno se cambia (canal, dirección, pausar la sincronización) o se elimina; al eliminarlo,
sus reservas quedan, pero ya no se sincronizan. Se cambia la dirección de la OTA sin cambiar el calendario de contabb.

**Lo que contabb lee de la OTA.** Cada 15 minutos (o con **Sincronizar ahora**), contabb lee el calendario de la OTA:

- cada reserva nueva desde hoy entra **confirmada**, en el canal **OTA**, asignada a la habitación, a nombre de «AIRBNB (POR COMPLETAR)» y
  **sin precio**, porque iCal no trae el huésped ni la tarifa. Sus observaciones guardan lo que trae el evento (en Airbnb, el enlace de la
  reserva y los últimos dígitos del teléfono). La recepción completa el titular y la tarifa;
- si la OTA cambia las fechas, la reserva se mueve, con su titular y su tarifa;
- si la reserva desaparece del calendario de la OTA (se canceló allá), contabb la cancela **sin penalidad**, mientras no tenga check-in;
- un evento que choca con otra reserva o un bloqueo de la habitación **no entra**: la última lectura lo dice («Revise: …») para que la
  recepción resuelva la sobreventa, por ejemplo cambiando de habitación la otra reserva; la siguiente lectura lo trae. También avisa si el
  tipo de habitación queda sobrevendido alguna noche.

La tabla muestra la hora y el resultado de la última lectura (eventos, reservas nuevas, cambiadas y canceladas, y lo que hay que revisar), o
por qué no se pudo leer. La reserva muestra de qué calendario viene.

**Lo que la OTA lee de contabb.** El calendario de contabb tiene, desde hoy y por 400 días, las noches en que la habitación **no se puede
vender**, sin datos del huésped: las de sus reservas y estadías, las de su bloqueo, y las que guardan las reservas de su tipo **todavía sin
habitación asignada** (las habitaciones libres del tipo, en su orden, las toman primero). Las reservas que vinieron de esa misma OTA no se le
devuelven. Así, una reserva de Booking.com cierra la habitación en Airbnb, y una reserva de la recepción o de la página del hotel, en
ambas. La OTA lee el calendario cada cierto tiempo, que ella fija: entre una lectura y otra puede haber una
sobreventa, que la lectura de contabb señala.

## Reportes

**Hotel → Reportes** tiene cinco pestañas. Cada una se puede imprimir y **descargar en CSV** (se abre en una hoja de cálculo).

### Ocupación

Entre dos fechas (por defecto, del primer día del mes a hoy), por día y por tipo de habitación:

- **disponibles**: las habitaciones activas que no estaban bloqueadas ese día;
- **vendidas**: las noches cargadas a una estadía. Un día cuenta cuando el **cierre del día** (o el check-out) cargó sus noches, así que los días
  sin cerrar salen vacíos;
- **ocupación**: vendidas entre disponibles;
- **ingreso por alojamiento**, sin IGV, con la **tarifa promedio (ADR)**, el ingreso por habitación vendida, y el **RevPAR**, el ingreso por
  habitación disponible.

### Ingresos

Lo cargado a las cuentas de las habitaciones entre dos fechas, facturado o no y sin los cargos anulados: noches, consumos del punto de venta
(por área), servicios y ajustes, con su valor sin IGV y su total.

### Segmentos

Las noches cargadas entre dos fechas agrupadas **por canal, plan tarifario, paquete o promoción** (elija el corte en **Por**). Cada fila
muestra las noches, el **alojamiento** sin IGV con su **tarifa promedio (ADR)**, lo cargado por los componentes del **paquete** (desayunos y
demás; no los consumos sueltos), el total, su **participación** en el total y los **descuentos** que dieron las promociones, sin IGV.

- Las estadías que no vienen de una reserva salen como **Sin reserva (walk-in)** en el corte por canal y como **Tarifa del hotel** en el
  corte por plan, igual que las reservas sin plan.
- Una noche con dos promociones acumulables figura en las dos, cada una con su parte del descuento; la fila de total la cuenta una vez.
- Las noches en dólares se toman en soles, al tipo de cambio con que se cargaron.

### Registro de huéspedes

Los huéspedes de las estadías que estuvieron en casa algún día entre las dos fechas, por fecha de ingreso: habitación y estadía, ingreso y
salida, nombre, documento, nacionalidad, país de residencia, procedencia y tarjeta andina. El CSV añade la fecha de nacimiento, el sexo, la
profesión y el motivo del viaje.

### Estadística mensual

Las cifras del mes para el **formulario T-1** de la encuesta mensual de turismo de establecimientos de hospedaje de MINCETUR, en el orden
de sus capítulos:

- **Capítulo II**, por clase de habitación (simple, doble y matrimonial, suite, triple, bungaló, otra): las habitaciones **ofertadas** con y
  sin baño (sin las bloqueadas todo el mes) y sus **plazas-cama**; los **arribos** de personas, las **habitaciones-noche** ocupadas y las
  **pernoctaciones**; y la **tarifa pública** por día hotelero con impuestos, en soles sin céntimos (la tarifa base del tipo con más
  habitaciones de esa clase).
- **Capítulo III**: los arribos por **día del mes**.
- **Capítulo IV**: arribos y pernoctaciones de los **no residentes** por **país de residencia** y de los **residentes en el Perú** (país de
  residencia Perú o vacío) por **región**, que sale de la procedencia (Arequipa, Cusco…).
- **Capítulo V**: los arribos por **motivo principal del viaje** (vacaciones, visitas a familiares, educación, salud, religión, compras,
  negocios, trabajo, otros), de residentes y no residentes, según lo que se anotó en el check-in.

Un **arribo** es un huésped el día que llega; una **pernoctación**, cada noche de cada huésped. El capítulo VI (puestos de trabajo) se llena
aparte. Para que salga bien, registre la clase y las plazas de cada tipo, la procedencia, el país de residencia y el motivo de cada huésped
(se corrigen en la estadía) y cierre cada día. contabb no envía la encuesta: traslade las cifras al formulario en línea de MINCETUR, que se
presenta hasta el octavo día hábil del mes siguiente.
