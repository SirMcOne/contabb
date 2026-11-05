# Preguntas frecuentes

Respuestas rápidas a las dudas más comunes.

## No veo una empresa en la barra superior

Su usuario solo ve las empresas asignadas. Pida al administrador de la licencia que la agregue en **Licencia → Usuarios → Empresas que puede ver**.

## Aparece «No tiene permiso para esta opción»

Su usuario no tiene esa acción permitida. El administrador la asigna en **Licencia → Usuarios → Acciones permitidas**.

## No puedo grabar un comprobante: el periodo está cerrado

El mes está cerrado. Quien tenga el permiso de periodos debe reabrirlo en **Contabilidad → Periodos**.

## El comprobante no cuadra

El total del debe debe ser igual al del haber. Revise los importes; las diferencias de centavos por tipo de cambio se ajustan solas, pero una diferencia mayor indica un importe mal digitado.

## La cuenta pide anexo, centro de costo o documento

Son reglas de la cuenta en el plan de cuentas. Complete el dato en la línea o, si la regla no corresponde, ajústela en **Base de datos → Plan de cuentas** (permiso de plan de cuentas).

## Emití una factura y no se generó el asiento

Falta alguna cuenta del asiento de provisión en **Facturación → Configuración**. Complétela y luego, desde el comprobante, genere el asiento.

## SUNAT rechazó mi comprobante

Lea el código y el mensaje de SUNAT en la vista del comprobante, corrija los datos y emita un comprobante nuevo (el rechazado no tiene validez). Puede usar **Copiar** para no volver a digitarlo.

## ¿Cuánto tiempo tengo para enviar un comprobante a SUNAT?

Hasta 3 días calendario después de la fecha de emisión. Con el envío directo, use **Firmar sin enviar** y luego **Pendientes de envío**, que muestra los días que quedan.

## ¿Puedo firmar y enviar después con NUBEFACT?

No. NUBEFACT firma y envía en la misma operación. La firma sin envío y el envío por lotes solo están disponibles con el canal SUNAT directo.

## La descarga del SIRE dice que SUNAT aún prepara la propuesta

SUNAT trabaja con un ticket. contabb lo guarda: vuelva en unos minutos y pulse **Consultar el ticket y comparar**. También puede descargar el archivo en SUNAT Operaciones en Línea y subirlo con **Comparar el archivo**.

## SUNAT acepta las credenciales pero no autoriza el SIRE

El usuario secundario SOL no tiene el perfil del SIRE. Asígneselo en SUNAT Operaciones en Línea (Gestión de usuarios secundarios) o use otro usuario que lo tenga.

## ¿Puedo eliminar un comprobante electrónico?

Solo los borradores sin número y los comprobantes enviados al **ambiente de pruebas** (estos, junto con su asiento). Un comprobante válido ante SUNAT se anula, no se elimina.

## ¿Cómo uso los mismos ítems en varias ventas?

Cree una **plantilla de venta** o guarde un comprobante como plantilla, y cárguela al emitir. Ver el manual de copias, plantillas, órdenes de venta y envío por lotes.

## Mis datos ¿los ve otra empresa?

No. Cada licencia ve solo sus registros; la base de datos lo garantiza fila por fila. Dentro de la licencia, cada usuario ve solo las empresas asignadas.
