# Guías de remisión

Emitir guías de remisión electrónicas remitente (tipo 09).

## Antes de empezar

- Registre una **serie** de guía de remisión en **Facturación → Configuración** (empieza con T).
- Las guías salen por **NUBEFACT** o **directo a la API REST de SUNAT**. El envío directo usa las credenciales de la **API de SUNAT** y el **usuario secundario SOL** de la configuración.

## Emitir una guía

1. Vaya a **Facturación → Guías de remisión → Nueva guía**, o desde una factura o boleta emitida pulse **Guía de remisión** para que se complete con sus datos.
2. Indique la **fecha de emisión** y la **fecha de traslado**.
3. Complete el **destinatario** (tipo y número de documento y nombre).
4. Elija el **motivo de traslado** (venta, compra, traslado entre establecimientos de la misma empresa, importación, exportación, etc.).
5. Registre el **punto de partida** y el **punto de llegada** con su **ubigeo** y dirección.
6. Elija la **modalidad de transporte**:
   - **Público**: datos del transportista (RUC y razón social).
   - **Privado**: placa del vehículo y datos del conductor (documento, nombres, apellidos y licencia), o vehículo de categoría M1 o L.
7. Indique el **peso bruto** y su unidad.
8. Registre los **bienes** (descripción, unidad y cantidad) y los **documentos relacionados** (por ejemplo, la factura F001-9).
9. Guarde y emita.

### Desde una orden de venta

**Entregar con guía**, en la orden, propone lo que falta entregar de cada ítem. Una orden puede entregarse en varias guías (ver **Órdenes de venta**).

### Números de serie

Los bienes que se controlan por número de serie muestran el campo **N.º de serie** bajo la descripción. Indique una serie por unidad; se imprimen en la descripción. Una guía de venta no se emite sin ellas.

## Después de emitir

Con el envío directo, SUNAT responde con un **ticket**; contabb consulta el resultado y guarda el **CDR** y el enlace del **código QR** que va en la representación impresa. Si SUNAT aún procesa la guía, consulte su estado más tarde desde la guía.

La **anulación** de una guía se hace en SUNAT Operaciones en Línea y luego se registra en contabb.

Desde la vista de la guía se puede **copiar** para emitir otra parecida.
