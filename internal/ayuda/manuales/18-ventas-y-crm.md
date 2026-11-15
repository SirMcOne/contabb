# Ventas y CRM

El menú **Ventas y CRM** sigue cada venta desde el primer contacto hasta su cobro:

1. Un **prospecto** se convierte en **oportunidad**.
2. La oportunidad avanza por el embudo con sus **actividades** y **cotizaciones**.
3. La cotización aceptada genera la **orden de venta**, que se canjea por la factura o boleta.
4. La factura queda en **cuentas por cobrar** hasta su **cobranza**.
5. El valor vendido da la **comisión** del vendedor.

## Permisos

- **crm**: prospectos, oportunidades, actividades y cotizaciones.
- **cobranza**: gestiones de cobranza y registro de cobros.
- **ventas_config**: vendedores, comisiones, líneas de crédito de los clientes y configuración de ventas.

Para generar la orden de venta desde una cotización se necesita además **Emitir comprobantes electrónicos**. Sin estos permisos se puede consultar todo, salvo las comisiones.

## Puesta en marcha

1. En **Ventas y CRM → Vendedores**, registre a cada vendedor con:
   - su código;
   - el porcentaje de **comisión**;
   - su **meta mensual** en soles;
   - su **usuario**, si tiene: así ve primero sus actividades y queda como vendedor de lo que registra.
2. En **Ventas y CRM → Configuración**, indique:
   - los días de **validez de las cotizaciones**;
   - si las órdenes que exceden la línea de crédito se **rechazan** o solo se avisan;
   - para las cobranzas, el **subdiario** y las cuentas de **retenciones del IGV** (40) y de **detracciones** (la del Banco de la Nación, 10).
3. En **Ventas y CRM → Clientes y crédito**, asigne a cada cliente su **línea de crédito**, su plazo y su **vendedor**.

## Prospectos

Un prospecto es un posible cliente antes de una venta concreta: contacto, empresa, RUC, teléfono, correo, origen (web, referido, feria…) y vendedor. Sus estados son:

- **nuevo**;
- **contactado**: se marca solo al registrarle una actividad;
- **calificado**;
- **descartado**;
- **convertido**.

Cuando hay una necesidad concreta, **Convertir en oportunidad**, con un título y un monto estimado.

## Oportunidades y embudo

**Ventas y CRM → Oportunidades** muestra el embudo en un tablero con una columna por etapa:

| Etapa | Probabilidad por defecto |
| --- | --- |
| Prospección | 10 % |
| Calificación | 25 % |
| Propuesta | 50 % |
| Negociación | 75 % |
| Ganada | 100 % |
| Perdida | 0 % |

Arrastre una tarjeta a otra columna para moverla. Para marcarla como **perdida** se pide el motivo. También puede moverla desde su página.

Cada columna suma sus montos en soles. Arriba se ve el total en curso y el **ponderado** por probabilidad, que es el pronóstico de ventas. Las tarjetas con el cierre previsto vencido se marcan en rojo.

Las oportunidades avanzan solas:

- al **cotizar**, pasan a **propuesta**;
- cuando el cliente **acepta** la cotización, pasan a **negociación**;
- al **generar la orden de venta**, quedan **ganadas**.

## Actividades

Llamadas, reuniones, correos, visitas y tareas. Se registran en un prospecto o una oportunidad:

- **agendadas**, con fecha y hora, para hacerlas después;
- o **ya hechas**, con su resultado.

**Ventas y CRM → Actividades** es la agenda: lo pendiente hasta una fecha, con lo atrasado en rojo. Marque cada actividad como **hecha** con su resultado.

## Cotizaciones

Una cotización se arma como una orden de venta: cliente, ítems, lista de precios y plantillas. Lleva además:

- su **validez**;
- las **condiciones** de pago y entrega;
- el **vendedor**;
- la **oportunidad**, si es parte de una.

Se numera COT-000001, COT-000002… y se imprime o guarda como PDF para enviarla al cliente.

Sus estados son:

| Estado | Significa |
| --- | --- |
| pendiente | Enviada, esperando al cliente |
| vencida | Pendiente después de su validez: modifíquela para extenderla, o cópiela |
| aceptada | El cliente la aceptó |
| rechazada | El cliente la rechazó, con el motivo |
| ordenada | Ya generó su orden de venta |
| anulada | |

**Generar orden de venta** crea la orden con los mismos ítems, el vendedor y la referencia a la cotización. Antes revisa la línea de crédito del cliente.

## Líneas de crédito

La línea de crédito de un cliente se compara con lo que **usa**: sus documentos por cobrar (en soles) más sus órdenes de venta aún sin facturar. Las órdenes en dólares se convierten al último tipo de cambio.

Al guardar una orden de venta, o generarla desde una cotización, si la línea se excede o el cliente tiene el crédito **bloqueado**:

- con **Rechazar las órdenes que exceden la línea**, la orden no se guarda;
- sin esa opción, se guarda con un aviso.

Los clientes sin línea registrada no se revisan.

## Cuentas por cobrar

**Ventas y CRM → Cuentas por cobrar** lee de los asientos los documentos de clientes con saldo en las cuentas **12** y **13**, a una fecha:

- la **antigüedad de saldos**: por vencer, 1 a 30, 31 a 60, 61 a 90 y más de 90 días;
- **por cliente**: su saldo y lo vencido en cada moneda, los días del documento más atrasado, la última gestión y el último compromiso de pago;
- **por documento**: cada documento con su vencimiento.

Se puede filtrar por cliente, moneda y vendedor, y ver solo lo vencido.

El **estado de cuenta** de un cliente reúne su línea de crédito, sus documentos pendientes y sus gestiones de cobranza, y se puede imprimir.

## Gestiones de cobranza

En el estado de cuenta del cliente, registre cada gestión:

- la fecha;
- el medio: llamada, correo, WhatsApp, visita o carta;
- el documento;
- lo que respondió el cliente;
- si se comprometió a pagar, la **fecha y el importe** del compromiso.

## Cobranzas

El cliente puede reportar su pago desde el **enlace de la orden de venta**, subiendo la constancia (ver **Órdenes de venta** en el manual de ventas). Esa evidencia no es la cobranza: regístrela aquí con el número de operación.

**Registrar cobranza** abre las cuentas por cobrar de una moneda. Para registrar el cobro:

1. Elija la fecha y la cuenta de caja o bancos.
2. Marque los documentos cobrados, con el importe de cada uno. Puede ser parcial.
3. Si corresponde, indique:
   - la **retención** del IGV que hizo el cliente agente de retención;
   - la **detracción** que depositó en la cuenta de la empresa en el Banco de la Nación.

Al guardar, contabb genera el asiento en el subdiario de cobranzas:

| Cuenta | Debe | Haber |
| --- | --- | --- |
| Caja o bancos | Lo recibido | |
| Retenciones del IGV | La retención | |
| Detracciones | La detracción | |
| Cuenta por cobrar de cada documento | | El importe cobrado |

En una cobranza **en dólares**, cada documento sale con sus propios soles (los del tipo de cambio de su emisión) y el dinero entra al tipo
de cambio compra del día del cobro: la diferencia va sola a la cuenta de ganancia o de pérdida por diferencia de cambio de la empresa (ver
**Diferencia de cambio realizada** en el manual de comprobantes contables). Los cobros en dólares de documentos en soles (en la caja del
punto de venta) entran a la cuenta en dólares al tipo de cambio de SUNAT y la diferencia va igual a esas cuentas. Los cobros en soles de
documentos en dólares (también en la caja) llevan los soles recibidos, y cada documento sale a sus propios soles.

Los recibos se numeran RC-000001, RC-000002… Para revertir un cobro, anule su asiento: el recibo queda anulado y los documentos vuelven a tener saldo.

## Comisiones

**Ventas y CRM → Comisiones**, con un mes elegido en el periodo, calcula la comisión de cada vendedor.

La **base** es el valor de venta sin IGV de las facturas y boletas aceptadas por SUNAT en el mes, menos sus notas de crédito. Los comprobantes en dólares se convierten al tipo de cambio de venta de su fecha.

Cada comprobante se atribuye a un vendedor así:

1. el vendedor de la **orden de venta** canjeada por el comprobante;
2. si no tiene, el **vendedor asignado al cliente**;
3. las notas de crédito, al vendedor del comprobante que modifican.

La comisión es la base por el porcentaje del vendedor. El **cumplimiento** es la base contra su meta. Las ventas sin vendedor se muestran aparte. El detalle de cada vendedor lista sus comprobantes.

Los comprobantes del **ambiente de prueba** no cuentan.
