# Alquileres

Contratos de alquiler sobre las unidades inmobiliarias, cronogramas, garantías, adelantos y facturación de cuotas por empresa.

## Configuración

En **Alquileres → Configuración**, para cada empresa que reciba garantías o adelantos: el **subdiario**, la cuenta de **depósitos recibidos en garantía** (46), la de **anticipos de clientes** (12) y el **tipo de documento** de los asientos.

Cada empresa que facture alquileres necesita además una **serie activa** de factura o de boleta en **Facturación → Configuración**.

## Crear un contrato

En **Alquileres → Contratos → Nuevo contrato**:

1. **Datos del contrato**: número, fecha de firma, inicio, fin y **día de pago** de las cuotas.
2. **Inquilino**: documento, número, nombre, correo y dirección (la factura exige la dirección).
3. **Unidades**: una o varias unidades inmobiliarias.
4. **Conceptos mensuales**: cada uno con su importe, si está afecto al IGV y la **empresa que lo factura**. El alquiler lo factura una propietaria; con **Agregar un concepto por propietaria** se reparte entre las copropietarias según sus cuotas. El mantenimiento lo factura la administradora.
5. **Observaciones**, si las hay.

El contrato se guarda en **borrador** y se puede modificar.

## Poner en vigencia

Al pasar el contrato a **vigente**, contabb genera el **cronograma mensual** por concepto: el primer y el último mes son proporcionales a los días. No se puede alquilar la misma unidad dos veces en las mismas fechas.

- Un contrato vigente sin cuotas facturadas puede **volver a borrador**.
- La **terminación anticipada** anula las cuotas posteriores a la fecha de término.

El **estado comercial** de cada unidad (arrendada, vacía o uso propio) sale de los contratos.

## Garantías y adelantos

En la sección **Garantías y adelantos** del contrato se agrega cada garantía o adelanto (tipo, empresa titular, importe y descripción) y se registran sus movimientos: **recepción**, **aplicación** y **devolución**, con la fecha, el importe y la cuenta de caja o banco (en la aplicación, la cuenta que se cancela). Se contabilizan en la empresa titular, con el inquilino como cliente, y el último movimiento se puede anular.

## Facturar cuotas

En **Alquileres → Facturar cuotas**, con el mes de la barra superior, se listan por contrato las cuotas que factura la empresa activa.

1. Marque los contratos a facturar.
2. Indique la **fecha de emisión** y si se deben **emitir ahora** (si no, quedan en borrador en Facturación).
3. Pulse **Crear comprobantes**.

Se crea **un comprobante por contrato**: factura si el inquilino tiene RUC, boleta si no, con una línea por concepto y, en meses parciales, los días que cobra («DEL 15/03 AL 31/03»). Si el comprobante se anula o se rechaza, sus cuotas vuelven a quedar por facturar.

El asiento de cada comprobante se genera desde Facturación como el de cualquier venta.

> La detracción del 12 % sobre alquileres no se marca sola: revísela en el borrador cuando corresponda.
