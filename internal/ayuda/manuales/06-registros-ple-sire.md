# Registros, PLE y SIRE

El registro de compras y de ventas, los libros electrónicos PLE, la comparación con la propuesta del SIRE y la validación de comprobantes ante SUNAT.

## Cómo se genera el registro

El documento del registro se crea solo al grabar un comprobante contable en un subdiario de **compras** o de **ventas**: contabb toma el tipo y número del documento, el proveedor o cliente, la base imponible, el IGV, los otros tributos y el total, convertidos a soles. Las notas de crédito figuran en negativo.

Los comprobantes electrónicos emitidos desde Facturación generan su asiento de provisión y, con él, el documento del registro de ventas.

## Consultar y corregir

En **Registros SUNAT → Registro de compras** o **Registro de ventas** se lista el mes. Pulse un documento para verlo; con el permiso de corregir documentos se pueden ajustar a mano sus datos (por ejemplo, la fecha de vencimiento o un tributo mal clasificado).

## Exportar y PLE

Desde el registro puede:

- **Exportar a Excel** (CSV) el mes.
- Generar los **libros electrónicos PLE**: 8.1 (compras), 8.2 (compras de no domiciliados, vacío) y 14.1 (ventas), listos para subir al PLE de SUNAT.

## Comparar con la propuesta del SIRE

En el registro pulse **Comparar con SIRE**. contabb compara la propuesta de SUNAT (RCE para compras, RVIE para ventas) con su registro y no envía nada a SUNAT.

Hay dos formas de traer la propuesta:

1. **Descargar de SUNAT y comparar**: contabb la pide a la API del SIRE con las credenciales de la empresa.
2. **Subir el archivo** descargado de SUNAT Operaciones en Línea (SIRE → Descargar propuesta), en .txt o .zip.

El resultado muestra cuántos documentos hay en la propuesta y en el registro, cuántos coinciden y la lista de diferencias: **solo en SUNAT**, **solo en contabb** e **importe distinto**, con los totales y el IGV de ambos lados.

### Ticket de la propuesta

SUNAT prepara la propuesta detrás de un **ticket**. Si no termina en unos segundos, contabb guarda el ticket, muestra su estado y la siguiente vez pulsa **Consultar el ticket y comparar** en lugar de pedir otra propuesta. Con **Pedir una propuesta nueva** se descarta el ticket guardado. Un ticket con error, que SUNAT ya no muestra o de más de 3 días se descarta solo.

### Credenciales necesarias

En **Facturación → Configuración**:

- **API de SUNAT**: client ID y client secret de la empresa.
- **Usuario secundario SOL** y su clave, con el perfil del SIRE asignado en SUNAT Operaciones en Línea.

Si SUNAT acepta las credenciales pero no autoriza el SIRE, contabb lo indica: asigne el perfil del SIRE al usuario secundario o use otro que lo tenga.

## Validar comprobantes ante SUNAT

Desde el registro, **Validar en SUNAT** consulta uno por uno los comprobantes del mes que aún no se conocen como válidos (hasta 200 por vez) y guarda la respuesta en cada documento: aceptado, anulado, autorizado o no existe. Los anulados o inexistentes se marcan para revisarlos. Usa las mismas credenciales de la API de SUNAT.
