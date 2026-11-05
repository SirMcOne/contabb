# Consultas con IA y asistente de ayuda

Dos herramientas de inteligencia artificial: las consultas sobre sus datos contables y el asistente que responde preguntas sobre el uso del sistema.

## Consultar con IA (sus datos)

En **Libros y reportes → Consultar con IA** escriba una pregunta en lenguaje natural, por ejemplo:

- «¿Cuáles fueron los 10 proveedores con más compras este año?»
- «¿Cuánto gastamos en mantenimiento por centro de costo este mes?»
- «Saldo de cuentas por cobrar por cliente al cierre del mes».

### Cómo funciona

1. Gemini convierte la pregunta en una consulta SQL sobre la base contable.
2. contabb la ejecuta en **solo lectura**, con un rol sin acceso a usuarios ni credenciales, limitada a su licencia y a las empresas que su usuario puede ver, con un tiempo máximo.
3. Se muestra la tabla con el resultado (hasta 500 filas), la explicación y la consulta usada.
4. En el plan **Enterprise**, el **CFO virtual** agrega un resumen ejecutivo: cifras clave, variaciones, alertas y una recomendación.

Cada consulta queda en una bitácora. Requiere el permiso «Consultar con IA»; las preguntas y los resultados se envían a Gemini.

Este módulo **no es un RAG**: no busca en documentos, sino que traduce la pregunta a SQL y responde con sus datos reales.

## Asistente de ayuda (los manuales)

En **Ayuda y manuales** el asistente responde preguntas sobre **cómo usar contabb**: «¿cómo anulo una factura?», «¿qué necesito para descargar la propuesta del SIRE?».

### Cómo funciona

El asistente es un **RAG** (generación aumentada con recuperación):

1. **Recupera**: busca en estos manuales las secciones más relacionadas con la pregunta.
2. **Genera**: Gemini redacta la respuesta usando **solo** esas secciones.
3. **Cita**: la respuesta indica las secciones usadas, con enlace para leerlas completas.

Si la respuesta no está en los manuales, el asistente lo dice en lugar de inventarla. El asistente no consulta sus datos contables. Si la IA no está configurada en el servidor, la ayuda muestra igualmente las secciones de los manuales que coinciden con la búsqueda.

## Buenas prácticas

- Pregunte por un periodo concreto («este mes», «en 2026») y por una empresa.
- Verifique las cifras importantes en los reportes oficiales (balance, mayor, registros) antes de tomar decisiones.
- No escriba datos sensibles en las preguntas.
