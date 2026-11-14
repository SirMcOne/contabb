# Licencia, empresas y usuarios

Cómo se organiza una licencia, cómo se agregan empresas y cómo se dan accesos a cada usuario.

## La licencia

La **licencia** agrupa a todas las empresas de un cliente de contabb: una empresa sola, un grupo económico o la cartera de un estudio contable. Cada licencia ve únicamente sus propios datos; el aislamiento lo aplica la base de datos, fila por fila, así que ningún usuario puede ver información de otra licencia.

Hay dos planes:

- **MYPE**: todas las funciones contables, de facturación y de activos.
- **Enterprise**: además, subdominio propio para ingresar y el resumen ejecutivo (CFO virtual) en las consultas con IA.

## Empresas

En **Licencia → Empresas** el administrador ve las empresas de la licencia. Cada empresa tiene su código (por ejemplo `0001`), razón social, RUC y país, y nace con:

- subdiarios, monedas y tipos de documento en las tablas generales;
- un plan de cuentas **básico**, **intermedio** (PCGE hasta 5 dígitos) o **completo**, que luego se puede ampliar o importar.

Los datos de la empresa activa se modifican en **Empresa**: razón social, RUC y las cuentas de **diferencia de cambio** (ganancia y
pérdida). En blanco, se usan las del plan contable de su país: 776101 y 676101 en el PCGE.

## Usuarios

En **Licencia → Usuarios** el administrador crea los usuarios y cambia sus claves.

Para cada usuario se indica:

- **Alias**: el nombre con el que ingresa (en mayúsculas).
- **Nombre**: el nombre completo.
- **Clave**: al menos 8 caracteres. Al modificar un usuario, deje la clave vacía para conservar la actual.
- **Administrador**: ve todas las empresas y puede hacerlo todo, incluso administrar usuarios.
- **Empresas que puede ver**: solo esas aparecen en su barra superior.
- **Acciones permitidas**: lo que puede hacer en esas empresas.

### Acciones permitidas

| Permiso | Qué permite |
| --- | --- |
| Registrar y modificar comprobantes | Asientos contables |
| Anular comprobantes | Anular asientos y comprobantes electrónicos |
| Corregir documentos de compras y ventas | Editar a mano el documento del registro |
| Crear y modificar anexos | Clientes, proveedores y otros auxiliares |
| Plan de cuentas y tablas generales | Cuentas, subdiarios, centros de costo, etiquetas |
| Registrar el tipo de cambio | Tipo de cambio diario |
| Cerrar y reabrir periodos | Cierre mensual |
| Datos de la empresa | Razón social y RUC |
| Emitir comprobantes electrónicos | Facturas, boletas, notas, guías, órdenes y plantillas de venta |
| Configurar facturación, series y productos | Credenciales, series, cuentas de provisión, catálogo, categorías y listas de precios |
| Registrar requerimientos de compra | Pedir lo que un área necesita comprar |
| Compras | Cotizaciones, órdenes de compra, recepciones, registrarlas como compra, programar y pagar a proveedores, evaluarlos y configurar compras |
| Inventarios | Almacenes, movimientos, tomas de inventario, costeo del mes y configuración de inventarios |
| Ventas y CRM | Prospectos, oportunidades, actividades y cotizaciones de venta |
| Cobranza | Gestiones de cobranza y registrar los cobros de clientes |
| Configurar ventas | Vendedores, comisiones, líneas de crédito de clientes y configuración de ventas |
| Cumplimientos | Ejecutar las órdenes de cumplimiento (checklist, evidencias) y abrirlas a mano |
| Aprobar cumplimientos | Aprobar u observar las órdenes, cerrarlas como «no aplica» y corregirlas |
| Configurar cumplimientos | Matriz de obligaciones, sus documentos y la configuración de avisos |
| Asistencia | Horarios, marcaciones, correcciones, solicitudes, importación del reloj y configuración |
| Aprobar asistencia | Aprobar o rechazar solicitudes de vacaciones, licencias y permisos, y las horas extra |
| Quiosco de marcación | Solo marcar en el quiosco: para el usuario del equipo del local |
| Aprobar compras | Aprobar requerimientos, órdenes de compra que superan el monto configurado y programaciones de pago |
| Tesorería | Importar extractos bancarios, conciliarlos, registrar sus cargos y abonos, y el flujo de caja |
| Punto de venta | Abrir turnos, vender, registrar ingresos y retiros de efectivo y cerrar con el arqueo |
| Configurar el punto de venta | Cajas, áreas, cuentas de los medios de pago y de la diferencia de caja, y control de stock |
| Elegir el almacén en el punto de venta | Al vender, cambiar el almacén del que sale cada producto |
| Elegir la lista de precios en el punto de venta | Al vender, usar otra lista de precios que la de la caja |
| Crédito en el punto de venta | Vender al crédito y dejar notas de venta por pagar, dentro de la línea de crédito del cliente; en el hotel, dejar el saldo del check-out al crédito |
| Pedidos del punto de venta | Mozos: tomar pedidos de mesas, para llevar y delivery, enviarlos a cocina y dar la precuenta, sin cobrar |
| Anular en el punto de venta | Anular productos de un pedido ya enviados a cocina, con su motivo |
| Hotel | Reservas, calendario de habitaciones y disponibilidad |
| Configurar el hotel | Tipos de habitación, habitaciones, tarifas por temporada y configuración |
| Sobreventa del hotel | Reservar o hacer el check-in aunque el tipo de habitación no tenga disponibilidad |
| Anular cargos del hotel | Anular cargos de la cuenta de una habitación, con su motivo |
| Limpieza del hotel | Tablero de limpieza: estado de las habitaciones, camarera y nota |
| Reportes del hotel | Ocupación, ingresos, registro de huéspedes y estadística mensual |
| Producción | Recetas y órdenes de producción: consumo de materiales e ingreso del producto terminado |
| Presupuestos | Crear presupuestos, cambiar los borradores y ver la ejecución presupuestal |
| Aprobar presupuestos | Aprobar y reabrir presupuestos |
| Activos fijos | Registrar, calcular la depreciación y dar de baja |
| Letras de cambio | Canjear, cobrar, pagar, descontar, renovar y devengar |
| Alquileres | Contratos, cronogramas, garantías y adelantos |
| Consultar con IA | Preguntas en lenguaje natural (se envían a Gemini) |

Un usuario sin un permiso puede consultar la información, pero no registrarla ni modificarla.

## Grupos económicos

Cuando varias empresas de la licencia comparten operaciones, contabb las conecta:

- **Copropiedad de inmuebles**: una unidad puede pertenecer a varias empresas por porcentajes; cada una deprecia y declara solo su parte (ver el manual de Activos fijos).
- **Alquileres**: un contrato puede tener conceptos que factura cada empresa (ver el manual de Alquileres).
- La matriz inmobiliaria se **consolida** para el usuario que tiene acceso a todas las copropietarias.
