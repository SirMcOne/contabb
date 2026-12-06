# AGENTS.md — contabb

Guía para cualquier agente que trabaje en este repositorio. Tiene cinco partes:

- **Parte A:** reglas permanentes del proyecto.
- **Parte B:** el ERP completo: arquitectura, módulos, tablas, rutas, permisos y cómo se conectan.
- **Parte C:** el proyecto **POS multirrubro**, detallado por fases (terminado y desplegado).
- **Parte D:** el proyecto **módulo de hoteles**, por fases (H1 a H5 desplegadas; H3b, la penalidad y el formulario T-1 hechos en local).
- **Parte E:** el proyecto en curso, **fase T1**: tasa del IGV por empresa y periodo, y adelantos con comprobante.

Léala entera antes de tocar código. Si algo de aquí contradice al código, manda el código: verifíquelo y corrija este archivo.

---

# Parte A. Reglas permanentes

## A.1 Qué es contabb

ERP para empresas del Perú (contabb.com). Un solo binario Go que sirve HTML renderizado en servidor.

- **Lenguaje:** Go 1.27 (`go.mod`), pgx v5, `html/template`.
- **Base de datos:** PostgreSQL. En local se usa la 16; **producción es 14.24**. No use nada de PG15+ (`MERGE`, `UNIQUE NULLS NOT DISTINCT`, `security_invoker`, etc.).
- **Frontend:** `internal/web/static/app.js` en **ES5** (sin `let`, `const`, flechas ni `fetch` con `async`), `app.css`, CSP estricta: **nada de scripts ni estilos en línea**; el comportamiento se engancha con atributos `data-*`.
- **Repositorio:** `SirMcOne/contabb`, rama `main`.

## A.2 Estructura

| Ruta | Contenido |
| --- | --- |
| `cmd/contabb` | El binario y sus subcomandos (`usuario`, etc.) |
| `internal/db/migrations/NNN_nombre.sql` | Migraciones numeradas. La última es `072_personas.sql`; la siguiente es **073** |
| `internal/contab` | Plan de cuentas, comprobantes contables (`contab.Save`), `contab.ValidationError` |
| `internal/money` | `money.Amount`: **int64 en céntimos**. Nunca `float64` para dinero |
| `internal/localization/pe/cpe` | Estructura del comprobante electrónico (`cpe.Comprobante`, `cpe.Item`), `Calcular`, `Validar` |
| `internal/facturacion` | Catálogo, listas de precios, CPE (`Guardar`, `Emitir`), órdenes de venta y su canje, guías |
| `internal/crm` | Línea de crédito, cobranzas (`Cobrar`), cotizaciones, vendedores |
| `internal/inventario` | Almacenes, movimientos manuales, kardex derivado, costeo mensual |
| `internal/produccion` | Recetas y órdenes de producción |
| `internal/pos` | Punto de venta: cajas, turnos, ventas, pagos, cierre |
| `internal/alquileres` | **Arrendamiento de inmuebles.** No es hotelería |
| `internal/web` | Handlers, `templates/*.html`, `static/`, permisos en `auth.go` |
| `internal/ayuda/manuales` | Manual del usuario en Markdown, un archivo por módulo |

## A.3 Convenciones de código

- **Idioma:** textos de la interfaz y mensajes de error en **español**; comentarios del código en **inglés**; mensajes de commit en español.
- **Seguridad por licencia (RLS):** toda tabla nueva lleva
  `licencia_id integer NOT NULL DEFAULT NULLIF(current_setting('app.licencia', true), '')::integer REFERENCES licencias ON DELETE CASCADE`,
  y se agrega al bloque `DO` del final de la migración que activa `ENABLE` + `FORCE ROW LEVEL SECURITY` y crea la política `licencia` (copie el de `044_pos.sql`).
- **Errores de validación:** devuelva `contab.ValidationError{...}` con frases en español; acumule varios antes de devolver.
- **Cuentas contables:** una cuenta puede exigir anexo (por ejemplo 104101) o centro de costo (639101). Todo asiento nuevo debe contemplarlo y las pruebas deben usar cuentas así.
- **Inventario derivado:** el stock **no se guarda**; el kardex se calcula con la consulta de `internal/inventario/kardex.go` (`movimientos`) a partir de movimientos manuales, recepciones, CPE aceptados y guías. Cambiar qué mueve stock es cambiar esa consulta.
- **Plantillas:** prefijo por módulo (`po_` punto de venta, `prod_` producción, `te_` tesorería…). Funciones disponibles: `amt0`, `fecha`, `fechahora`, `hora` (hora del Perú), `decimas`.
- **Permisos:** se declaran en `internal/web/auth.go` y se usan en `s.handle("GET /ruta", handler, "permiso")`. Cada permiso nuevo va también en el manual `02`.
- **Estilo:** imite el código vecino: misma densidad de comentarios, nombres en español para el dominio, funciones cortas.

## A.4 Pruebas y verificación

- Suite completa: `go test -p 1 ./...` con `CONTABB_TEST_DATABASE_URL` apuntando al clúster local de pruebas (puerto 5434; la clave está en `.env`, no la copie).
- `go vet ./...` debe quedar limpio.
- Cada página nueva lleva su prueba de render en `internal/web/server_test.go`.
- Las pruebas de otros módulos que emiten comprobantes usan `facturacion.UsarCanal` con un canal falso.
- Después de cambiar código: `graphify update .`.
- Antes de dar algo por terminado, pruébelo en el navegador local (configuración `contabb`, puerto 8090).

## A.5 Reglas de trabajo (obligatorias)

- **Commit, push y despliegue solo con un sí explícito del usuario**, y el sí vale para esa acción, no para las siguientes.
- **Nunca** modificar archivos en `\\servidor`.
- **Credenciales:** las reales (SOL, certificados, NUBEFACT, SMTP) las escribe el usuario; nunca se repiten en el chat ni se guardan en el repositorio. Las de prueba se generan al azar, se anotan temporalmente en `.env` como `CONTABB_PRUEBA_*`, y al terminar se borran, se rotan las claves de los usuarios de prueba y se eliminan sus sesiones.
- **No subir al repositorio** los archivos privados de la raíz (hojas de cálculo del plan de cuentas y ubigeo, la plantilla CSV del plan y las notas `.md` sin seguimiento), ni `privado/`.
- **Nombre del producto:** siempre «contabb». No mencione nombres anteriores del proyecto ni de otros productos en archivos con seguimiento ni en commits.
- **Producción:** no crear ni cambiar licencias o usuarios sin aprobación. No tocar el servicio PostgreSQL del sistema local.
- **Despliegue:** `deploy/desplegar.sh contabb.com www.contabb.com`. Su chequeo final suele mostrar `000` porque el servicio tarda en arrancar: verifique a mano el servicio, las migraciones y las páginas.

---

# Parte B. El ERP completo

## B.1 Arquitectura

```
navegador ──HTTPS──> nginx ──> contabb servir (127.0.0.1:8090) ──pgx──> PostgreSQL (base contabb)
                                  │
                                  ├─ NUBEFACT (OSE) / SUNAT SEE (SOAP) / API REST SUNAT (guías, SIRE, consultas)
                                  ├─ Decolecta (RUC, DNI, tipo de cambio)
                                  ├─ SMTP (correo de comprobantes, boletas, avisos)
                                  └─ Gemini / Vertex AI (consultas con IA, asistente de ayuda)
```

- **Un binario** (`cmd/contabb`) con plantillas, estilos y manuales incrustados (`embed`). Subcomandos: `servir`, `migrar`, `licencia`, `usuario`, `empresa`, `plataforma`.
- **Migraciones** (`internal/db/migrations`) se aplican al arrancar, en orden, registradas en `schema_migrations`. No se editan las ya aplicadas: todo cambio es una migración nueva.
- **Tres roles de base de datos:**
  - dueño (`CONTABB_DATABASE_URL`): migraciones y comandos;
  - `contabb_app` (`CONTABB_APP_DATABASE_URL`): la web, sin privilegios de dueño, sujeta a RLS; `db.GrantApp` le da permisos sobre las tablas;
  - `contabb_ia`: solo lectura para las consultas con IA, sin tablas de usuarios ni credenciales.
- **Multi-licencia por RLS:** cada petición fija `app.licencia` (`db.ConLicencia(ctx, licencia)`); toda tabla de datos filtra por `licencia_id`. Dentro de una licencia, casi todo además lleva `empresa_id`: un usuario ve solo las empresas que tiene asignadas.
- **Localización:** el núcleo (`internal/contab`) no conoce leyes. `internal/localization` define la interfaz `Pais`; `internal/localization/pe` implementa Perú (RUC, PCGE, hoja de trabajo, PLE, SIRE, PLAME, T-Registro). El menú de los módulos peruanos se muestra con `session.EsPeru()`.
- **Secretos:** credenciales de terceros cifradas con AES-GCM (`internal/secreto`) usando `CONTABB_CLAVE_MAESTRA`. La clave maestra nunca se muestra ni se cambia.

## B.2 La capa web (`internal/web`)

- `server.go`: `Server` con un campo por servicio (`svc` contab, `fac`, `inv`, `cmp`, `crm`, `pos`, `prod`, `pln`, …), creados en `New` en orden de dependencia (por ejemplo `pos.New(pool, s.fac, s.crm)`, `produccion.New(pool, s.inv)`). Cerca de 370 rutas en `routes()`.
- `s.handle("MÉTODO /ruta", handler, permiso)` (en `auth.go`) exige sesión y el permiso; `accesoLibre` = cualquier usuario con sesión, `accesoAdmin` = administrador de la licencia.
- `s.render(w, r, "plantilla", page{Title, S, Active, Errors, Flash, Data})`. Cada `templates/x.html` se compila con `layout.html` y los `_*.html` compartidos; el nombre de la página es el del archivo sin extensión. `Active` marca el ítem del menú.
- Patrón de formulario: GET muestra, POST valida; si hay `contab.ValidationError`, vuelve a mostrar el formulario con `Errors`; si va bien, `setFlash` y redirección 303.
- CSRF: todo formulario POST lleva `<input type="hidden" name="csrf" value="{{.S.CSRF}}">`.
- `data-confirm` en un formulario pide confirmación; `data-print` imprime; `data-pos` activa la caja.
- `server_test.go` renderiza cada plantilla con datos de ejemplo y busca textos esperados: toda plantilla nueva debe agregarse ahí.

### Permisos (`auth.go`)

`comprobantes`, `anular`, `documentos`, `anexos`, `plan`, `tipo_cambio`, `periodos`, `empresa`, `facturar`, `facturacion`, `requerimientos`, `compras`, `compras_aprobar`, `inventario`, `crm`, `cobranza`, `ventas_config`, `cumplimiento`, `cumplimiento_aprobar`, `cumplimiento_config`, `asistencia`, `asistencia_aprobar`, `asistencia_quiosco`, `tesoreria`, `pos`, `pos_config`, `produccion`, `presupuestos`, `presupuestos_aprobar`, `activos`, `letras`, `alquileres`, `planilla_ver`, `planilla`, `ia`. El administrador de la licencia los tiene todos. `planilla` implica `planilla_ver`.

## B.3 Módulos

Para cada módulo: paquete, migraciones, qué hace, funciones de entrada, rutas, manual. Los detalles funcionales completos están en el manual correspondiente (`internal/ayuda/manuales/NN-*.md`) y en el `README.md`.

### B.3.1 Plataforma, licencias, empresas y usuarios

- **Paquetes:** `internal/plataforma`, `internal/web/auth.go`, `internal/password` (bcrypt). Migraciones 003, 004, 025, 071.
- **Licencia:** cliente del servicio, con código, subdominio, plan (el plan Enterprise habilita el resumen ejecutivo de IA), suspensión y pagos.
- **Usuarios de licencia:** administrador o usuario con empresas y permisos asignados. Ingreso con licencia + usuario + clave, o usuario + clave en el subdominio. Tablas `usuarios`, `sesiones`.
- **Consola de la plataforma** (`/plataforma`, solo dominio principal): dueño del sistema, con usuarios y sesiones propios; licencias, pagos, solicitudes de demo, correo de la plataforma, legislación laboral, cronograma tributario de SUNAT. Trabaja con el rol dueño.
- **Respaldo y limpieza de datos** (`plataforma/limpieza.go`, migración 071): `POST /plataforma/respaldo` descarga `pg_dump -Fc` de toda la base (`PgDump`, con `CONTABB_DATABASE_URL`; `pg_dump` debe estar en el PATH del servicio) y lo registra en `plataforma_respaldos`. Con un respaldo de menos de una hora (`VigenciaRespaldo`), la ficha de la licencia programa la limpieza (`licencia_limpiezas`, una pendiente por licencia) para 12 horas después (`EsperaLimpieza`); se puede cancelar hasta entonces y se avisa al correo de contacto de la licencia. `Limpiador` (cada minuto, en `ListenAndServe`) ejecuta las vencidas: borra en una transacción las `TablasLimpiadas` de la licencia (movimientos; correlativos contables), reabre los periodos y quita las etiquetas de activos y letras; conserva las `TablasConservadas` (series electrónicas con su último número). **Toda tabla nueva va en una de las dos listas**: `TestTablasClasificadas` falla si no, o si el orden de borrado rompe una clave foránea.
- **Sitio público** y formulario de demo (`/contacto`).
- **Manuales:** 01, 02.

### B.3.2 Núcleo contable (`internal/contab`)

- **Migraciones:** 001, 002, 016, 017, 072.
- **Plan de cuentas** (`cuentas`): básico, intermedio (1765) o completo (2439) al crear la empresa; importable (CSV, JSON, Excel) y exportable. Reglas por cuenta: `imputable`, `tipo_anexo` (exige anexo), centro de costo obligatorio, `nivel_saldo` (control por documento), `requiere_venc`, cuentas automáticas (destino 9x/79, variación 20/61).
- **Anexos** (`anexos`): clientes, proveedores, trabajadores, bancos; validación de RUC y búsqueda en SUNAT/RENIEC vía Decolecta.
- **Personas** (`personas`, `persona_documentos`, migración 072; `web/personas.go`): una por documento y por licencia, compartida por sus empresas. `anexos`, `trabajadores`, `hot_huespedes` y `prospectos` tienen `persona_id`, que ponen disparadores con `persona_de(licencia, tipo, número, nombre)`: crea la persona si falta, une el DNI con el RUC 10 que lo contiene, y un carné o pasaporte sin tipo con el del mismo número; los números sin dígitos distintos de cero (clientes varios) no son nadie. El nombre, la dirección, el correo y el ubigeo viven en la persona: lo que trae una escritura del anexo la actualiza, lo vacío se toma de ella, y los demás anexos de la persona reciben la copia (los disparadores evitan la recursión con `pg_trigger_depth()`). La lista y la ficha muestran solo lo de las empresas del usuario.
- **Tablas generales** (`tablas_generales`): subdiarios, monedas, tipos de documento (`contab.TablaTiposDocumento`), etc.
- **Tipo de cambio** diario (`tipos_cambio`), traído de SUNAT.
- **Comprobantes** (`comprobantes` + líneas): `contab.Save(ctx, empresa, usuario, VoucherInput)` / `SaveWithNotice`. Bimoneda MN/US, numeración por subdiario y mes, debe = haber, ajuste de redondeo, anulación (`Annul`), cierre de periodos. `LineInput{Cuenta, AnexoCodigo, CentroCosto, DH, Importe, TipoDoc, NumDoc, FechaDoc, FechaVen, Glosa}`.
- **Centros de costo** jerárquicos por código (1 → 101 → 10101) con destino propio a la clase 9 contra la 79 (`centros.go`).
- **Etiquetas analíticas** por dimensión (`internal/etiquetas`).
- **Reportes:** diario, mayor, balance de comprobación con hoja de trabajo del PCGE.
- **Registros de compras y ventas** (`registros.go`): se generan al grabar comprobantes de esos subdiarios (`RegistroDesdeDocumento`); PLE 8.1, 8.2, 14.1; comparación con SIRE; validación en SUNAT.
- **Manuales:** 03, 04, 05, 06.

### B.3.3 Facturación electrónica (`internal/facturacion`, `internal/localization/pe/{cpe,see,nubefact,sunatapi,gre}`)

- **Migraciones:** 005, 006, 007, 010, 011, 012, 020, 021, 023, 036, 037.
- **Modelo:** `cpe.Comprobante` (tipo 01 factura, 03 boleta, 07 nota de crédito, 08 nota de débito; serie, número, cliente, moneda, ítems, cuotas, anticipos, detracción, percepción, retención, `FormatoPDF` A4/A5/TICKET) y `cpe.Item`. `cpe.Calcular` calcula totales igual que NUBEFACT. Tabla `cpe` (`datos jsonb`, `estado`, `ambiente`, `comprobante_id`).
- **Estados:** borrador → (firmado) → pendiente → aceptado / rechazado; anulado y `baja_pendiente`.
- **Flujo:** `Guardar` (borrador) → `Emitir` (envía por el canal de la empresa: NUBEFACT o SUNAT directo; en pruebas, `UsarCanal`) → si es aceptado, `provision` genera el asiento (cuenta por cobrar con el cliente como anexo, IGV, ventas por `CuentaVentas` del ítem o la de la configuración) y el registro de ventas. `GenerarAsiento` lo rehace.
- **Envío directo a SUNAT** (`see`): XML UBL 2.1 firmado, SOAP billService, CDR. Firmar sin enviar y enviar por lotes desde «Pendientes de envío».
- **Otros:** envío programado, consulta y anulación, correo al cliente, plantillas de venta, copia de comprobantes, series y numeración (`series.go`), lotes, comprobantes de retención (tipo 20).
- **Guías de remisión** (`guias.go`, tipo 09): por NUBEFACT o API REST de SUNAT; desde un comprobante o desde una orden de venta (`GuiaDesdeOrden`).
- **Catálogo** (`catalogo.go`, migración 031): `productos` (código, descripción, unidad, código SUNAT, valor unitario, moneda, tipo de IGV, cuenta de ventas, tipo B/S, inventariable, categoría, marca, tipo de existencia, valor y cuenta de compra, detracción, stock mínimo, lotes, series), `catalogo_categorias` (cuentas de ventas, compras, existencias, variación, costo), `listas_precios` + `listas_precios_items`. `ProductosParaVender(ctx, empresa, q, lista)`.
- **Órdenes de venta** (`ordenes.go`, migraciones 022, 035): recibos internos numerados `OV-000001`, sin SUNAT ni asiento. `GuardarOrden`, `AnularOrden`, `CerrarOrden`, `Canjear(ids, fecha)` (varias del mismo cliente en un comprobante), `CanjearParcial`, enlace público con pagos subidos por el cliente (`ordenes_enlace.go`). Vuelven a quedar por canjear si el comprobante se elimina, anula o rechaza.
- **Manuales:** 07, 08, 09.

### B.3.4 Compras y proveedores (`internal/compras`)

- **Migraciones:** 031, 032, 037, 070.
- Requerimientos con aprobación; cotizaciones y cuadro comparativo; órdenes de compra con aprobación desde un monto; recepciones (bienes o conformidad de servicios, parciales, con guía); registro de la factura con cruce de tres vías (asiento en el subdiario de compras, registro de compras, control de duplicados); cuentas por pagar (42, 43) con antigüedad; programación de pagos con detracción y retención; pagos con asiento; evaluación de proveedores. **Pagos por archivo** (`bancos.go`, migración 070): cuentas bancarias del proveedor (`proveedor_cuentas`: banco por código de `entidad_financiera`, que son los tres primeros dígitos del CCI; corriente, ahorros o detracciones del Banco de la Nación; principal por moneda) y de las cuentas 10 de la empresa (`compras_cuentas_banco`, en la configuración); `Abonos` elige la cuenta del proveedor en el mismo banco que paga o la principal por CCI; `ArchivoDetracciones` genera el depósito masivo de SUNAT por internet (caso 1 del instructivo: cabecera de 68 bytes, detalle de 107, soles enteros, nombre `D`+RUC+lote) con lote AANNNN guardado en `programaciones_pago.detraccion_lote`; el bien o servicio va en `programaciones_pago_lineas.detraccion_codigo` (`CodigoDetraccion`). Los formatos de BCP, BBVA, Interbank y Scotiabank quedan pendientes de los layouts que entregue el usuario. Prueba: `pagoArchivos` en `TestCicloDeCompra`, `TestPagosBancosRender`.
- **Permisos:** `requerimientos`, `compras`, `compras_aprobar`. **Manual:** 16.

### B.3.5 Inventarios (`internal/inventario`, `internal/series`)

- **Migración:** 033. Opcional por empresa (`inventario_config`: activo, desde, almacén por defecto, método promedio o PEPS, cuentas de consumo, producción, etc.).
- **Almacenes** (`almacenes`: código, descripción, dirección, establecimiento, activo).
- **Kardex derivado** (`kardex.go`, `movimientos`): une movimientos manuales (`inventario_movimientos`, tabla 12 de SUNAT), recepciones de compra, comprobantes aceptados sin guía (salida 01; notas de crédito tipos 1, 6, 7 como entrada 24), guías aceptadas (motivos 01, 03, 14). **Hoy las ventas y guías salen del almacén por defecto de la configuración.** `Calcular` valoriza; `Stock(fecha, almacen)`, `KardexDe`.
- Transferencias, lotes con vencimiento (salida por vencimiento más próximo), stock mínimo, tomas de inventario con ajuste, números de serie por unidad (`internal/series`).
- **Costeo mensual** (`costeo.go`): `Costear` y `Contabilizar` (costo de ventas 69/20, devoluciones, faltantes, sobrantes, consumo en producción, producción terminada).
- **PLE** 12.1 y 13.1 (`localization/pe/ple_inventario.go`).
- **Permiso:** `inventario`. **Manual:** 17.

### B.3.6 Ventas y CRM (`internal/crm`)

- **Migración:** 034.
- Prospectos, oportunidades y embudo, actividades, cotizaciones que pasan a órdenes de venta, vendedores con comisión y meta.
- **Línea de crédito:** `clientes_credito` (límite en soles, días, vendedor, bloqueado). `Cliente.Usado()` = deuda en 12 y 13 + órdenes sin canjear. `VerificarCredito(doc, monto, previo)` rechaza o avisa según `ventas_config.bloquear_credito`; **un cliente sin registro pasa**.
- **Cuentas por cobrar** desde los asientos (12, 13), antigüedad, estado de cuenta, gestiones y compromisos.
- **Cobranzas:** `Cobrar(Cobranza)` genera el recibo con su asiento (incluye retención del IGV y detracción del cliente). El POS la usa al cerrar el turno.
- **Permisos:** `crm`, `cobranza`, `ventas_config`. **Manual:** 18.

### B.3.7 Punto de venta (`internal/pos`)

Ver la Parte C, sección C.3.

### B.3.8 Producción (`internal/produccion`)

- **Migración:** 045.
- **Recetas** (`recetas` + `receta_insumos`; órdenes en `produccion_ordenes` + `produccion_consumos`): producto que se elabora, rendimiento por lote, materiales con merma, mano de obra e indirectos por lote; `CostoEstandar`.
- **Órdenes:** `NuevaOrden` (planificada), `Terminar` (movimiento 10 de salida de materiales y 19 de entrada del producto, documento OP), `Recalcular`, `Anular`.
- **Permiso:** `produccion`. **Manual:** 24.

### B.3.8b Hotel (`internal/hotel`)

- **Migraciones:** 052 (H1: tipos, habitaciones, tarifas, reservas y calendario), 053 (H2: huéspedes, estadías, folio y cierre del día), 054 (H3: adelantos y check-out cobrados en la caja de la recepción del POS) y 055 (H4: cargo a habitación desde el POS y tablero de limpieza); H5 (reportes) no tiene migración. Queda la exportación a no domiciliados (H3b), en la Parte D.
- **Permisos:** `hotel`, `hotel_config`, `hotel_sobreventa`, `hotel_anular`, `hotel_limpieza`, `hotel_reportes`; el crédito del check-out usa `pos_credito`. **Manual:** 25.

### B.3.9 Tesorería (`internal/tesoreria`) y presupuestos (`internal/presupuesto`)

- **Tesorería** (migración 042): extractos bancarios importados, conciliación automática y manual, asiento de cargos y abonos del banco, estado de conciliación, flujo de caja proyectado y real. Permiso `tesoreria`. Manual 21.
- **Presupuestos** (migración 043): por cuenta, centro de costo y mes; versiones y aprobación; ejecución presupuestal. Permisos `presupuestos`, `presupuestos_aprobar`. Manual 22.

### B.3.10 Activos fijos, inmuebles, letras y alquileres

- **Activos** (`internal/activos`, migraciones 013, 014, 018): dos libros (NIIF y tributario), depreciación mensual, bajas, retiros parciales, inmuebles por unidad con alícuotas, copropiedad entre empresas, reclasificación, matriz, PLE 7.1. Manual 10.
- **Letras** (`internal/letras`, migración 015): canje, cronograma, cartera, descuento, protesto, renovación, devengo de intereses. Manual 11.
- **Alquileres** (`internal/alquileres`, migración 019): contratos de inmuebles, cronograma, garantías y adelantos, facturación desde el cronograma. **No es hotelería.** Manual 12.

### B.3.11 Trabajadores, planillas y asistencia

- **Planilla** (`internal/planilla`, migraciones 026–030): ficha del T-Registro, derechohabientes, ceses, legislación laboral con vigencias (solo editable desde la consola), cuadro de horas, planilla mensual, gratificaciones, CTS, liquidación, asientos y provisiones, boletas, PLAME, AFPnet. Permisos `planilla_ver`, `planilla`. Manual 15.
- **Asistencia** (`internal/asistencia`, migración 041): horarios, marcaciones (portal del trabajador con PIN, quiosco, reloj), registro de control, solicitudes, horas extra, paso a planilla. Manual 20.

### B.3.12 Cumplimientos (`internal/cumplimiento`)

- **Migraciones:** 038–040. Matriz de obligaciones, recurrencias, órdenes con checklist y evidencias, aprobación con sello SHA-256 e inmutabilidad, enlaces con compras y contratistas, hallazgos, indicadores, cronograma tributario. Manual 19.

### B.3.13 IA y ayuda

- **IA** (`internal/ia`, migración 008): preguntas en lenguaje natural → SQL de solo lectura con `contabb_ia`, limitado a la licencia y empresas del usuario. Manual 13.
- **Ayuda** (`internal/ayuda`): manuales incrustados, búsqueda BM25 y asistente que responde solo con las secciones encontradas. Toda función nueva visible debe documentarse en su manual.

## B.4 Cómo se conectan los módulos

| Origen | Destino | Mecanismo |
| --- | --- | --- |
| Comprobante electrónico aceptado | Contabilidad | `facturacion.provision` → `contab.SaveWithNotice` + registro de ventas |
| Comprobante aceptado sin guía | Inventario | Rama CPE de `inventario.movimientos` (salida 01) |
| Guía aceptada | Inventario | Rama de guías (salida 01) |
| Recepción de compra | Inventario | Rama de recepciones (entrada 02) |
| Factura de compra | Contabilidad | `compras` → asiento y registro de compras |
| Orden de venta | CRM (crédito usado) | `crm.Cliente.Usado()` |
| Orden de venta | Comprobante | `facturacion.Canjear` / `CanjearParcial` |
| Venta del POS | Comprobante | `pos.Vender` → `facturacion.Guardar` + `Emitir` |
| Cierre de turno del POS | Cobranzas | `pos.Contabilizar` → `crm.Cobrar` por medio y día |
| Orden de producción | Inventario | `inventario_movimientos` operación 10 y 19 |
| Costeo mensual | Contabilidad | `inventario.Contabilizar` |
| Planilla | Contabilidad | `planilla` → asiento y provisiones |
| Alquiler | Comprobante | Facturación desde el cronograma |

## B.5 Configuración y entorno

- **Variables:** `CONTABB_DATABASE_URL`, `CONTABB_APP_DATABASE_URL` (o `CONTABB_SIN_RLS=1` en desarrollo), `CONTABB_DOMINIO`, `CONTABB_ADDR`, `CONTABB_HTTPS`, `CONTABB_CLAVE_MAESTRA`, `CONTABB_DECOLECTA_TOKEN`, `CONTABB_SMTP_*`, `CONTABB_IA_*`, `CONTABB_SUNAT_BETA` (pruebas contra SUNAT beta).
- **Local:** Windows; Go en `C:\Program Files\Go\bin`; clúster de pruebas PostgreSQL 16 en `.pgdata`, puerto 5434 (base `contabb_test` para las pruebas). Compilar con `go build -o bin/contabb.exe ./cmd/contabb`; servidor local en el puerto 8090.
- **Producción:** VM de GCP (`libroreclamo-vm`, us-central1-a), servicio systemd `contabb`, nginx, PostgreSQL 14.24, `/etc/contabb/contabb.env`, respaldos diarios a Cloud Storage con prueba de restauración mensual (ver `README.md`).

## B.6 Configuración que cada empresa debe completar

Lo que falta es responsabilidad del usuario; el sistema avisa sin bloquear:

- Facturación: subdiario de ventas, cuentas de IGV, ventas y por cobrar, series, canal de envío y credenciales.
- Compras: subdiario, cuentas.
- Inventarios: activar, fecha de inicio, almacén por defecto, cuentas de costo y consumo.
- POS: cajas con series y cuenta de efectivo, cuentas de los medios de pago, subdiario de cobranzas en ventas.
- Producción: cuentas de consumo y de producción terminada.
- Planilla: régimen, establecimiento, subdiario y mapa de cuentas.

---

# Parte C. Proyecto: POS multirrubro

## C.1 Objetivo y alcance

Que el mismo punto de venta sirva, sin perder sencillez, para:

- **bodega o minimarket:** escanear, cobrar, siguiente cliente;
- **tienda retail** con varias tiendas y almacenes;
- **restaurante, cafetería o bar:** mesas, rondas, comandas, precuenta, cuenta dividida;
- **mayorista o venta con cuenta corriente:** notas de venta y crédito.

**Fuera de alcance:** hotelería. Se hará después como módulo propio. Lo único que se deja previsto aquí es que el medio de pago sea extensible (ver C.6.3), para que «cargo a habitación» entre luego sin rehacer nada.

El documento de origen es `mejoras-POS.md` (cinco pilares). Este archivo lo reemplaza como referencia de trabajo.

## C.2 Decisiones ya tomadas por el usuario

1. **Hotelería queda para después**, como módulo aparte.
2. **Nota de venta = orden de venta existente.** Es un control interno para llevar la cuenta del cliente; el comprobante (boleta o factura) se emite después por canje. No se crea un documento nuevo.
3. **Venta al crédito usa la línea de crédito que ya existe en el CRM** (tabla `clientes_credito`, función `crm.VerificarCredito`). No se crea otra.
4. **Áreas virtuales:** los productos que no mueven kardex igual se asignan a un área (cocina, bar, mostrador) con su centro de costo, para reportes y comandas.

## C.3 Estado actual (verificado en el código)

Describe el POS **antes de la fase 1**. Lo que cada fase cambió está en la bitácora (C.10).

### Punto de venta (`internal/pos/pos.go`, migración `044_pos.sql`)

| Tabla | Qué guarda |
| --- | --- |
| `pos_config` | Por empresa: cuentas y anexos de tarjeta, billetera y transferencia |
| `pos_cajas` | `codigo`, `nombre`, `serie_boleta`, `serie_factura`, `lista` (lista de precios), `cta_efectivo`, `anexo_efectivo`, `activo` |
| `pos_turnos` | Un turno abierto por caja (índice único parcial), `fondo`, `contado`, `cerrado`, `cerrado_por` |
| `pos_ventas` | `turno_id`, **`cpe_id NOT NULL UNIQUE`**, `total`, `recibido` |
| `pos_pagos` | Clave `(venta_id, medio)`; `medio` ∈ efectivo, tarjeta, billetera, transferencia; `cobranza_id` |
| `pos_movimientos` | Ingresos y retiros de efectivo del turno |

Funciones:

- `Preparar(empresa, caja, Venta)`: arma el `cpe.Comprobante` con la serie y la lista de la caja. Rechaza productos en otra moneda y productos con número de serie. Completa nombre y dirección del cliente desde `anexos`.
- `Cobro(total, pagos)`: reparte los pagos, calcula recibido y vuelto.
- `Vender`: `facturacion.Guardar` + inserta `pos_ventas` y `pos_pagos` + `facturacion.Emitir`. Si el envío falla, el comprobante queda en borrador.
- `CerrarTurno` → `Contabilizar`: un recibo `crm.Cobrar` **por medio de pago y día**, contra la línea por cobrar del asiento de cada comprobante. Las ventas sin asiento (comprobante no aceptado) quedan pendientes.
- `Resumen.EfectivoEsperado() = Fondo + cobros en efectivo + Ingresos − Retiros`; `Diferencia() = Contado − Esperado`. **La diferencia solo se muestra; no se contabiliza.**

Web: `internal/web/pos.go`, rutas `/pos`, `/pos/cajas/{id}/abrir`, `/pos/turnos`, `/pos/turnos/{id}`, `/pos/turnos/{id}/vender`, `/pos/turnos/{id}/{accion}`, `/pos/config`. Plantillas `po_inicio`, `po_turnos`, `po_turno`, `po_vender`, `po_config`. Permisos `pos` y `pos_config`. En `app.js`, el bloque `form[data-pos]` calcula total y vuelto en vivo y maneja el Enter del lector.

### Lo que condiciona el diseño

- **Un solo almacén de venta por empresa.** En el kardex, las salidas por CPE y por guía usan `inventario_config.almacen` (`cfg.almacen`). No hay almacén por caja, por comprobante ni por línea.
- **El stock sale cuando el CPE está aceptado** (`estado IN ('aceptado','baja_pendiente')`, ambiente distinto de beta). Un borrador no mueve stock.
- **`cpe.Item` no tiene almacén, área, centro de costo ni nota.** Sí tiene `Producto` y `CuentaVentas`.
- **El catálogo no tiene código de barras.** El lector funciona hoy solo si el código de barras es el código del producto. `ProductosParaVender` busca por prefijo de código o por texto en la descripción.
- **Productos:** `tipo` (B bien, S servicio), `inventariable`, `categoria`, `lotes`, `series`. Las categorías (`catalogo_categorias`) dan las cuentas de ventas, compras, existencias, variación y costo.
- **Órdenes de venta** (`internal/facturacion/ordenes.go`, migraciones 022 y 035): no van a SUNAT ni generan asiento. Estados: pendiente, parcial, en canje, canjeada, anulada. Se canjean enteras (`Canjear(ids, fecha)`, varias órdenes en un comprobante) o por partes (`CanjearParcial`). `ordenes_venta_canjes` enlaza orden, línea, cantidad y CPE. **Una orden sin guía no mueve stock.**
- **Crédito** (`internal/crm/crm.go`): `clientes_credito` tiene `limite` (soles; 0 = sin crédito), `dias`, `bloqueado`, `vendedor`. `Cliente.Usado()` suma la deuda en cuentas 12 y 13 **más las órdenes de venta sin canjear**. `VerificarCredito(doc, monto, previo)` rechaza o avisa según `ventas_config.bloquear_credito`. **Un cliente sin registro de crédito pasa la verificación.**
- **Vencimiento de la cuenta por cobrar:** `facturacion/asiento.go` lo toma de la última cuota (`v.Cuotas`).
- **Formato ticket:** el comprobante ya admite `FormatoPDF: "TICKET"` y el POS lo usa. No existen vistas de impresión propias del POS (precuenta, comanda).
- **Producción:** las recetas son de productos inventariables. No hay descargo de insumos ligado a ventas.

## C.4 Principios de diseño

1. **Una venta, un documento.** `pos_ventas` sigue representando un cobro con un único documento (CPE u orden de venta). Lo que agrupa varias ventas es el **pedido**.
2. **El pedido es la cuenta abierta.** Sirve igual para «venta en espera» de una bodega que para una mesa. Se introduce en la fase 2 y la fase 4 le agrega mesas, rondas y comandas.
3. **Nada nuevo si ya existe.** Notas de venta = órdenes de venta. Crédito = `clientes_credito`. Reportes por área = categoría + área + centro de costo.
4. **El kardex sigue siendo derivado.** No se guardan saldos; se amplía la consulta.
5. **Valores por defecto que no cambian nada.** Una empresa que no configure nada nuevo debe ver el POS de hoy. Toda columna nueva lleva `DEFAULT` neutro y las pruebas actuales deben pasar sin tocarlas.
6. **Cada fase se despliega sola**, con su migración, sus pruebas, su manual y su prueba en navegador.

## C.5 Modelo de datos objetivo

Resumen de todo lo que se agrega; el detalle por fase está en C.6.

| Objeto | Fase | Cambio |
| --- | --- | --- |
| `pos_areas` | 1 | **Nueva.** `empresa_id`, `codigo`, `descripcion`, `centro_costo`, `almacen` (de dónde salen sus insumos), `comanda` (boolean), `activo`. PK `(empresa_id, codigo)` |
| `catalogo_categorias` | 1 | `+ area text DEFAULT ''` |
| `productos` | 1 | `+ area text DEFAULT ''` (prevalece sobre la categoría), `+ almacen_venta text DEFAULT ''` (prevalece sobre la caja), `+ codigo_barras text DEFAULT ''` con índice único parcial `(empresa_id, codigo_barras) WHERE codigo_barras <> ''` |
| `pos_cajas` | 1 | `+ almacen text DEFAULT ''` (vacío = el de `inventario_config`) |
| `pos_config` | 1 | `+ cta_faltante`, `+ cta_sobrante`, `+ stock` (`permitir`, `avisar`, `bloquear`; por defecto `permitir`) |
| `pos_turnos` | 1 | `+ diferencia_comprobante_id bigint REFERENCES comprobantes` |
| `cpe.Item` (JSON) | 1 | `+ almacen`, `+ area`, `+ centro_costo`, todos `omitempty` |
| `pos_cajas` | 2 | `+ vista` (`lista`, `cuadricula`), `+ ancho_ticket` (80, 58) |
| `pos_pedidos`, `pos_pedido_lineas` | 2 | **Nuevas.** Cuenta abierta (ver C.6.2) |
| `pos_ventas` | 2 | `+ pedido_id bigint REFERENCES pos_pedidos`, `+ lista text DEFAULT ''` |
| `pos_ventas` | 3 | `cpe_id` pasa a admitir NULL; `+ orden_id bigint UNIQUE REFERENCES ordenes_venta`; `CHECK ((cpe_id IS NULL) <> (orden_id IS NULL))` |
| `pos_pagos` | 3 | El `CHECK` de `medio` agrega `credito` |
| `pos_config` | 3 | `+ cta_anticipos`, `+ notas_venta boolean DEFAULT false` |
| `pos_cajas` | 4 | `+ modalidades text[] DEFAULT '{directa}'` |
| `pos_mesas`, `pos_comandas` | 4 | **Nuevas** |
| `pos_pedidos`, `pos_pedido_lineas` | 4 | `+ mesa_id`, `+ personas`, `+ ronda`, `+ enviado`, etc. |
| `pos_config` | 5 | `+ descargo_recetas` (`no`, `cierre`) |
| `pos_turnos` | 5 | `+ descargo_movimiento_id bigint REFERENCES inventario_movimientos` |

Permisos nuevos: `pos_almacen` (cambiar el almacén de una línea), `pos_precios` (cambiar la lista de precios al vender), `pos_credito` (vender al crédito o a cuenta), `pos_pedidos` (tomar pedidos sin cobrar: mozos), `pos_anular` (quitar líneas ya enviadas a cocina).

## C.6 Plan por fases

### C.6.1 Fase 1 — Almacén por caja y por línea, áreas, cierre completo

**Para quién:** retail con varias tiendas; base de todo lo demás.

**Migración `046_pos_almacenes.sql`:** lo marcado «1» en C.5.

**Dominio**

1. **Resolución del almacén de una línea**, en `pos.Preparar`:
   1. el que eligió el cajero en la línea, si tiene el permiso `pos_almacen`;
   2. si no, `productos.almacen_venta`;
   3. si no, `pos_areas.almacen` del área del producto;
   4. si no, `pos_cajas.almacen`;
   5. si no, vacío (el kardex usará `inventario_config.almacen`).
   Solo se escribe en `Item.Almacen` cuando el producto es inventariable. Valide que el almacén exista y esté activo.
2. **Resolución del área:** `productos.area`; si está vacía, `catalogo_categorias.area`. Se copia a `Item.Area`, y el centro de costo del área a `Item.CentroCosto`.
3. **Kardex** (`inventario/kardex.go`, rama de CPE): cambiar `cfg.almacen` por
   `COALESCE(NULLIF(it.x->>'almacen', ''), cfg.almacen)`.
   Verifique que las notas de crédito que devuelven mercadería (tipos 1, 6, 7) conserven el almacén de la línea original; si la nota se arma copiando los ítems, ya lo heredan.
4. **Asiento de ventas** (`facturacion/asiento.go`): la línea de la cuenta 70 debe llevar `Item.CentroCosto` cuando existe, agrupando por (cuenta, centro de costo). Antes de cambiarlo, lea cómo agrupa hoy y qué hace cuando la cuenta 70 exige centro de costo.
5. **Control de stock al vender** (`pos_config.stock`):
   - `permitir`: como hoy.
   - `avisar`: la venta sale y el aviso dice qué producto quedó en negativo.
   - `bloquear`: se rechaza la venta.
   El disponible es `inventario.Stock(fecha, almacen)` **menos lo vendido en comprobantes en borrador del POS**, porque los borradores todavía no mueven el kardex.
6. **Código de barras:** `Preparar` acepta el código del producto o su `codigo_barras`. Va en el formulario del catálogo. La importación CSV/Excel trae las columnas `codigo_barras`, `area` y `almacen_venta`; un archivo sin esas columnas conserva lo que tenía cada producto.
7. **Diferencia de arqueo** en `CerrarTurno`, con `contab.Save`, subdiario de cobranzas (`ventas_config.subdiario_cobros`):
   - faltante: cargo a `cta_faltante`, abono a la cuenta de efectivo de la caja (con su anexo);
   - sobrante: cargo a la cuenta de efectivo, abono a `cta_sobrante`.
   Guarde el id en `pos_turnos.diferencia_comprobante_id`. Si la cuenta no está configurada, el cierre no falla: avisa y deja la diferencia sin contabilizar, con un botón para hacerlo después (como ya ocurre con los cobros).
   Cuentas sugeridas en la ayuda: faltante 659 (gasto) o 141 (por cobrar al cajero); sobrante 759.
8. **Resumen del turno** (`pos.Resumen`), con desgloses nuevos:
   - por tipo de documento (facturas, boletas, notas de venta, notas de crédito);
   - por almacén;
   - por área;
   - por medio de pago, como hoy.
   Los desgloses por almacén y área salen de `cpe.datos->'items'`.

**Web:** `po_config` (áreas, cuentas de diferencia, control de stock), formulario de caja (almacén), `po_vender` (selector de almacén por línea solo con `pos_almacen`), `po_turno` (desgloses), catálogo (área, almacén de venta, código de barras), categorías (área). Reporte nuevo `/pos/reportes/areas`: ventas por área y centro de costo entre dos fechas.

**Pruebas**

- Dos cajas con almacenes distintos: cada venta descuenta del suyo.
- `productos.almacen_venta` prevalece sobre la caja.
- Venta sin nada configurado: el kardex queda igual que hoy.
- `bloquear` rechaza y cuenta los borradores.
- Cierre con faltante y con sobrante: asiento cuadrado, con anexo cuando la cuenta lo exige.
- La cuenta 70 con centro de costo obligatorio recibe el del área.

**Criterio de terminado:** suite verde, prueba en navegador con dos almacenes, manual 23 y manual 17 actualizados.

### C.6.2 Fase 2 — Caja rápida: cuadrícula, cuentas en espera, lista de precios, tickets

**Para quién:** bodega, panadería, cafetería sin mesas.

**Migración `047_pos_pedidos.sql`**

```sql
CREATE TABLE pos_pedidos (
    licencia_id  ...,                      -- as every table
    id           bigserial PRIMARY KEY,
    empresa_id   integer NOT NULL REFERENCES empresas ON DELETE CASCADE,
    caja_id      integer NOT NULL REFERENCES pos_cajas,
    numero       integer NOT NULL,         -- per company, shown as P-000123
    modalidad    text NOT NULL DEFAULT 'directa'
                 CHECK (modalidad IN ('directa', 'llevar', 'delivery', 'salon')),
    referencia   text NOT NULL DEFAULT '', -- "señora del polo rojo", a table name later
    cliente_doc  text NOT NULL DEFAULT '',
    cliente_nombre text NOT NULL DEFAULT '',
    telefono     text NOT NULL DEFAULT '',
    direccion    text NOT NULL DEFAULT '',
    lista        text NOT NULL DEFAULT '',
    estado       text NOT NULL DEFAULT 'abierto'
                 CHECK (estado IN ('abierto', 'cobrado', 'anulado')),
    usuario_id   integer REFERENCES usuarios ON DELETE SET NULL,
    creado       timestamptz NOT NULL DEFAULT now(),
    cerrado      timestamptz,
    UNIQUE (empresa_id, numero)
);

CREATE TABLE pos_pedido_lineas (
    licencia_id  ...,
    pedido_id    bigint NOT NULL REFERENCES pos_pedidos ON DELETE CASCADE,
    linea        integer NOT NULL,
    producto     text NOT NULL,
    cantidad     numeric(22, 10) NOT NULL CHECK (cantidad > 0),
    cobrada      numeric(22, 10) NOT NULL DEFAULT 0, -- quantity already charged
    almacen      text NOT NULL DEFAULT '',
    nota         text NOT NULL DEFAULT '',
    anulada      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (pedido_id, linea)
);
```

El precio **no** se guarda en la línea: se toma de la lista al cobrar, como hoy. Así un pedido en espera nunca cobra un precio viejo. (Si el negocio lo pide después, se agrega un precio pactado opcional.)

**Dominio**

- `GuardarPedido`, `Pedido`, `PedidosAbiertos(caja)`, `AnularPedido`.
- `Vender` acepta `PedidoID`: cobra las líneas pendientes, marca `cobrada` y, si no queda nada, cierra el pedido. `pos_ventas.pedido_id` guarda el enlace.
- **«Poner en espera»** en la pantalla de venta guarda lo digitado como pedido y limpia la pantalla; **«Recuperar»** lo vuelve a cargar.
- **Lista de precios:** con el permiso `pos_precios`, el cajero elige otra lista para esa venta (`Venta.Lista`); se guarda en `pos_ventas.lista`.
- **Un turno no cierra** con pedidos abiertos de su caja: el cierre lista cuáles son y permite anularlos o dejarlos para el siguiente turno (los pedidos son de la caja, no del turno).

**Interfaz**

- **Cuadrícula** (`pos_cajas.vista = 'cuadricula'`): pestañas por categoría o área y un botón por producto; tocar agrega una unidad a la venta. Los datos van en atributos `data-*` generados por el servidor; el JS es ES5 y sin dependencias. El buscador y el lector siguen funcionando en la misma pantalla.
- **Límite:** la cuadrícula muestra los productos activos con precio de la lista de la caja; si pasan de unos 300, se cargan por categoría.
- **Tickets:** vista HTML de impresión propia, `GET /pos/ventas/{id}/ticket`, con `@page { size: 80mm auto; margin: 0 }` o 58 mm según `pos_cajas.ancho_ticket`, tipografía monoespaciada y el QR del comprobante. Clase CSS `.ticket` y reglas dentro de `@media print` en `app.css`. Verifique primero qué produce hoy el formato `TICKET` del comprobante para no duplicarlo.
- Atajos de teclado: F2 cobrar, F4 poner en espera, Esc limpiar la línea. Documentarlos en la pantalla.

**Pruebas:** pedido en espera y recuperado; cobro parcial de un pedido; cambio de lista con y sin permiso; cierre bloqueado por pedidos abiertos; render de cuadrícula y ticket.

### C.6.3 Fase 3 — Documento al cobrar: comprobante, nota de venta o crédito

**Para quién:** mayoristas, negocios con clientes de cuenta corriente.

**Migración `048_pos_documentos.sql`:** lo marcado «3» en C.5.

**a) Nota de venta (orden de venta)**

- Se habilita por empresa con `pos_config.notas_venta` y exige el permiso `pos_credito` cuando queda sin pagar.
- `Vender` con `Documento: "orden"` llama a `facturacion.GuardarOrden` y guarda `pos_ventas.orden_id`.
- Dos casos:
  1. **Pagada al momento:** hay `pos_pagos`. Como todavía no hay comprobante ni cuenta por cobrar, al cerrar el turno el recibo abona a **`pos_config.cta_anticipos`** (122, anticipos de clientes) con el anexo del cliente. Cuando la orden se canjea y el comprobante se acepta, un asiento de aplicación cancela la 12 del comprobante contra la 122.
  2. **A cuenta (sin pago):** no hay `pos_pagos` ni asiento. Requiere cliente identificado y pasa por `crm.VerificarCredito`, que ya cuenta las órdenes sin canjear como crédito usado.
- **Stock:** la nota de venta del POS sí descuenta. En el kardex:
  - rama nueva: líneas de `ordenes_venta` que tengan `pos_ventas.orden_id`, no anuladas, como salida (operación 01, origen `O`), con el almacén de la línea y la fecha de la orden;
  - en la rama de CPE, excluir los comprobantes que canjean esas órdenes (`NOT EXISTS` sobre `ordenes_venta_canjes` + `pos_ventas`), igual que ya se hace con las órdenes entregadas con guía.
  Revise `inventario/costeo.go` para que el origen `O` se costee como venta.
- **Cobrar una cuenta:** pantalla «Cuentas por cobrar del cliente» en el POS: lista sus notas de venta abiertas, se eligen, se canjean con `facturacion.Canjear` (varias órdenes en un comprobante) y se cobra el comprobante resultante como una venta normal.
- **Cierre del turno:** lista las notas de venta del turno que siguen sin canjear y ofrece **canjear en lote las pagadas** (una boleta por nota, a «clientes varios» cuando no hay cliente). Es el valor por defecto recomendado, porque el comprobante debe emitirse cuando se entrega el bien o se recibe el pago; dejarlas abiertas es decisión de la empresa.

**b) Venta al crédito con comprobante**

- Medio de pago `credito` en `pos_pagos` (queda registrado para el cierre, sin `cobranza_id`).
- Requisitos: permiso `pos_credito`; cliente identificado **con registro en `clientes_credito`, `limite > 0` y no bloqueado**. Ojo: `VerificarCredito` deja pasar a quien no tiene registro; el POS debe exigirlo antes de llamarla.
- El comprobante sale con `MedioPago: "CREDITO"` y una cuota con vencimiento a `clientes_credito.dias` días, para que el asiento tome ese vencimiento.
- Se puede combinar con otros medios: parte al contado y el saldo al crédito.
- `Contabilizar` ignora el medio `credito`; `EfectivoEsperado` no cambia; el resumen del turno muestra «Créditos otorgados».

**c) Medios de pago extensibles**

Los medios dejan de estar repartidos en `switch` y mapas sueltos: una tabla en código (`medios`) dice de cada uno su nombre, si entra a la gaveta, si genera cobranza y de dónde sale su cuenta. Así «cargo a habitación» será después una fila más.

**Pruebas:** nota pagada (anticipo y aplicación al canjear); nota a cuenta que excede la línea; stock descontado una sola vez antes y después del canje; anulación de la nota devuelve el stock; crédito sin registro rechazado; venta mixta contado + crédito; cierre con canje en lote.

### C.6.4 Fase 4 — Restaurante: mesas, rondas, comandas, precuenta y cuenta dividida

**Para quién:** restaurante, cafetería, bar.

**Migración `049_pos_salon.sql`**

- `pos_cajas.modalidades text[]`: cuáles ofrece la caja (`directa`, `llevar`, `delivery`, `salon`). Con solo `directa`, la pantalla es la de hoy.
- `pos_mesas`: `empresa_id`, `id`, `codigo`, `nombre`, `zona`, `capacidad`, `activo`.
- `pos_pedidos`: `+ mesa_id` (índice único parcial: una mesa, un pedido abierto), `+ personas`, `+ mozo_id`.
- `pos_pedido_lineas`: `+ area`, `+ ronda integer`, `+ enviado timestamptz`, `+ anulada_por`, `+ motivo`.
- `pos_comandas`: `id`, `pedido_id`, `area`, `ronda`, `creado`, `impresa`; sirve para reimprimir.
- `pos_config`: `+ producto_recargo` (servicio que se agrega como línea en delivery o empaque).

**Dominio**

- **Plano de mesas:** libres, ocupadas (con tiempo y total) y con precuenta pedida.
- **Rondas:** «Enviar» marca las líneas nuevas como enviadas y genera una comanda **por área** con sus notas («sin hielo»). Las notas van a la comanda, **no** al comprobante.
- **Quitar una línea ya enviada** exige `pos_anular` y motivo; queda registrado.
- **Mover o unir mesas:** cambiar `mesa_id`, o pasar las líneas de un pedido a otro.
- **Precuenta:** vista de impresión con el detalle y el total, rotulada «No es comprobante de pago».
- **Cuenta dividida**, tres formas, todas como varias `pos_ventas` del mismo pedido, cada una con su documento:
  1. por ítems: se eligen líneas (o cantidades) para cada comprobante;
  2. en partes iguales: N comprobantes, cada uno con la fracción 1/N de cada línea;
  3. por monto: no se ofrece, porque un comprobante necesita ítems, no solo un importe.
  Para fraccionar use aritmética exacta (`big.Rat`), como `fraccion` en `facturacion/ordenes.go`, y cargue el redondeo al último comprobante para que la suma dé el total del pedido.
- **Para llevar y delivery:** piden nombre y teléfono (y dirección en delivery), agregan el recargo si está configurado y emiten la comanda al guardar.
- **Mozos:** con `pos_pedidos` y sin `pos` pueden tomar pedidos y pedir la precuenta, pero no cobrar.

**Comandas: decisión técnica**

Un sistema web no puede imprimir solo en la impresora de cocina. Opciones, en orden de preferencia:

1. **Pantalla de cocina:** `GET /pos/estaciones/{area}`, lista de comandas pendientes que se refresca sola y se marcan como listas. Sin impresoras ni instalación.
2. **Impresión desde el navegador en modo quiosco** (`--kiosk-printing`): imprime sin diálogo en la impresora predeterminada de esa PC. Sirve si la caja y la impresora de cocina están en la misma PC o hay una PC por estación.
3. **Agente local de impresión:** un programa aparte por local. Solo si un cliente lo exige; es otro proyecto.

Se implementan 1 y 2.

**Pruebas:** una mesa, dos rondas, dos áreas → cuatro comandas; anulación con permiso; división por ítems en factura + boleta; división en tres partes iguales que suma exacto; mesa liberada al cobrar todo; turno que no cierra con mesas abiertas.

### C.6.5 Fase 5 — Descargo de insumos por receta

**Para quién:** restaurantes y cafeterías que costean.

**Migración `050_pos_recetas.sql`:** lo marcado «5» en C.5.

- **Recetas de productos no inventariables:** hoy `internal/produccion` las limita a inventariables. Permita la receta de un plato que no se almacena; esa receta no admite órdenes de producción, solo descargo por venta.
- **Al cerrar el turno** (`descargo_recetas = 'cierre'`): por cada producto vendido en el turno (comprobantes aceptados y notas de venta) que tenga receta activa y no sea inventariable, se calculan los insumos: cantidad vendida × insumo ÷ rendimiento ÷ (1 − merma). Se registra **un** movimiento de inventario de salida (operación 10, documento `TC` + número de turno) desde el almacén del área del producto o, si no tiene, el de la caja.
- Es **idempotente**: `pos_turnos.descargo_movimiento_id`; repetir el cierre no duplica. «Recalcular descargo» anula el movimiento y lo vuelve a crear, para cuando se anuló una venta o se corrigió una receta.
- **Contabilidad:** el costeo mensual ya contabiliza la operación 10 contra `inventario_config.cta_consumo`. Para un restaurante eso es su costo de ventas; la ayuda debe explicar qué cuenta poner.
- Las ventas con comprobante todavía en borrador se descargan cuando se acepte y se recalcule.

**Pruebas:** plato con receta y merma; dos áreas con almacenes distintos; cierre repetido no duplica; recálculo tras anular una venta.

## C.7 Reglas que valen para todas las fases

- **Compatibilidad:** `go test -p 1 ./...` verde antes y después; ninguna prueba existente se modifica para que pase, salvo que la fase cambie a propósito ese comportamiento, y entonces se explica en el commit.
- **Datos existentes:** toda migración debe correr sobre producción con ventas reales del POS. Columnas con `DEFAULT`, sin reescrituras que bloqueen tablas grandes, y `cpe.datos` antiguos (sin `almacen` ni `area`) deben seguir leyéndose.
- **Facturación fuera del POS:** los campos nuevos de `cpe.Item` son opcionales. El formulario de facturación normal no los pide en la fase 1; si se quiere almacén por línea también ahí, es un pedido aparte.
- **Dinero y cantidades:** importes en `money.Amount`; cantidades como texto decimal o `big.Rat`; nunca `float64` para algo que se cobra.
- **Documentación por fase:** manual `23-punto-de-venta.md`; `17` si cambia inventarios; `24` si cambia producción; permisos en el `02`; viñetas del `README`.
- **Interfaz:** español, ES5, sin scripts en línea, usable con teclado y lector, y en pantalla táctil (botones de la cuadrícula de al menos 44 px).
- **Impresión:** todo ticket, precuenta o comanda es una vista HTML con CSS de impresión; no se generan PDF nuevos.

## C.8 Puntos que hay que verificar en el código antes de cada fase

Son suposiciones de este plan que no se comprobaron línea por línea:

1. ~~Cómo agrupa el asiento la cuenta 70~~ **Verificado:** `provision` agrupa `ventas` solo por cuenta y la línea no lleva centro de costo. La fase 1 agrupa por (cuenta, centro de costo) y pasa `LineInput.CentroCosto`.
2. ~~Notas de crédito~~ **Verificado:** se escriben a mano en facturación (no se copian del original), así que no heredan `almacen`: la devolución entra al almacén por defecto. Limitación aceptada en la fase 1; el POS no emite notas.
3. ~~Formato `TICKET`~~ **Verificado:** con NUBEFACT el PDF lo genera NUBEFACT (`formato_de_pdf`); con envío directo, contabb usa `cpe_impresion`, siempre en A4. La fase 2 agrega `po_ticket` (80/58 mm), que reutiliza `impresionDatos` (QR, letras, hash) para ambos canales.
4. ~~Costeo por origen~~ **Verificado:** `costeo.go` clasifica por operación (01 salida = costo de ventas), no por origen; el origen `O` con operación 01 se costea como venta.
5. ~~`crm.Cobrar` contra 122~~ **Verificado:** no; solo acepta documentos con saldo por cobrar. Los anticipos y su aplicación se registran con `contab.Save` en `pos/documentos.go`.
6. ~~Validación de recetas~~ **Verificado:** `produccion.producto` exige inventariable para el producto y los materiales. La fase 5 lo relaja solo para el producto de la receta (bien no inventariable, no servicio) y `NuevaOrden` rechaza las recetas de esos productos.

## C.9 Decisiones pendientes del usuario

| # | Pregunta | Propuesta por defecto |
| --- | --- | --- |
| 1 | ¿La nota de venta pagada se contabiliza como anticipo (122) al cerrar el turno? | Sí |
| 2 | ¿Se permite nota de venta pagada a cliente no identificado? | Sí, y se canjea en lote al cierre |
| 3 | ¿El faltante de caja es gasto o cuenta por cobrar al cajero? | Configurable; la ayuda sugiere ambas |
| 4 | ¿Comandas por pantalla de cocina, por impresora o ambas? | Ambas (opciones 1 y 2 de C.6.4) |
| 5 | ¿Los pedidos abiertos pasan al turno siguiente o bloquean el cierre? | Bloquean, con opción de traspasarlos |
| 6 | ¿El control de stock por defecto? | `permitir` (como hoy) |

## C.10 Bitácora

Actualice esta tabla al terminar cada fase.

| Fase | Estado | Commit | Notas |
| --- | --- | --- | --- |
| 1. Almacenes, áreas y cierre | Desplegada | d2ca833 | Migración 046. Código: `internal/pos/areas.go` (áreas, stock, diferencia, desgloses, `VentasPorArea`), `pos.go`, `facturacion/catalogo.go` y `asiento.go`, `inventario/kardex.go`, `cpe.Item` (`almacen`, `area`, `centro_costo`). Web: `/pos/config` (áreas, cuentas de diferencia, stock), `/pos/reportes/areas`, `/pos/turnos/{id}/diferencia`, permiso `pos_almacen`. Prueba: `pos/areas_test.go`. `pos.New` ahora recibe `contab` e `inventario`. La importación de productos lleva `codigo_barras`, `area` y `almacen_venta` (solo cambian si el archivo trae la columna) |
| 2. Caja rápida y pedidos | Desplegada | 4d27bdb | Migración 047. `internal/pos/pedidos.go` (`PonerEnEspera`, `PedidosAbiertos`, `Pedido`, `AnularPedido`, `VentaDePedido`, `Ticket`); `Venta.Lista/PedidoID/Referencia`; `Caja.Vista/AnchoTicket`; `CerrarTurno(..., dejarPedidos)`. Web: espera y recuperación en `/pos/turnos/{id}/vender` (`accion=espera`, `?pedido=`), `/pos/turnos/{id}/anular-pedido`, `/pos/ventas/{id}/ticket`, permiso `pos_precios`, cuadrícula y atajos en `app.js`. Prueba: `pos/pedidos_test.go`. **Diferencia con el plan:** al cobrar un pedido se cobra todo lo que está en pantalla y el pedido queda cobrado; el cobro parcial de un pedido queda para la cuenta dividida de la fase 4 (la columna `cobrada` ya existe). El cambio de lista no recalcula los precios de la pantalla al momento (sí el comprobante) |
| 3. Nota de venta y crédito | Desplegada | 4d27bdb | Migración 048 (`pos_ventas.cpe_id` opcional + `orden_id`, medio `credito`, `pos_pagos.anticipo_id/aplicacion_id`, `pos_config.cta_anticipos/notas_venta`). `pos/documentos.go`: `verificarCredito`, `CanjearNotas`, `Contabilizar` (cobranzas, anticipos 122 con documento `OV` en las tablas, aplicación), `Venta.Documento/PuedeCredito`, `CerrarTurno(..., Cierre)`. Kardex: rama `O` y exclusión de los CPE que canjean órdenes de caja y de sus guías. Web: tipo «Nota de venta», campo Crédito, permiso `pos_credito`, opción de canje en lote al cerrar, «Aplicar los canjeados». Prueba: `pos/documentos_test.go`. **Diferencias con el plan:** no hay pantalla «cuentas del cliente» en el POS (el canje se hace en Facturación → Órdenes de venta); `Cliente.Usado()` cuenta también las notas ya pagadas como pedidos sin facturar; el vencimiento de la línea aplicada es la fecha del comprobante |
| 4. Restaurante | Desplegada | 4d27bdb | Migración 049 (`pos_cajas.modalidades`, `pos_mesas`, `pos_pedidos.mesa_id/personas/mozo_id` con una mesa = un pedido abierto, `pos_pedido_lineas.area/ronda/enviado/anulada_por/motivo`, `pos_comandas`, `pos_config.producto_recargo`). `pos/salon.go`: `Mesas`, `GuardarMesa`, `NuevoPedido`, `AgregarLineas`, `Enviar`, `AnularLinea`, `MoverPedido`, `UnirPedidos`, `Precuenta`, `Comandas`, `MarcarLista`, `cobroDePedido`; `VentaParte` (partes iguales con 10 decimales, la última toma el resto); `ItemVenta.Linea` cobra en parte una línea (`cobrada`) y el pedido se cierra cuando no queda nada. Web `internal/web/salon.go`: `/pos/turnos/{id}/salon`, `/pos/pedidos/{pid}` (+ acciones, `precuenta`, `comandas`), `/pos/cocina`, `/pos/comandas/{cid}/lista`; permisos `pos_pedidos` (mozos) y `pos_anular`; `data-recargar` y `data-autoimprimir` en `app.js`. Pruebas: `pos/salon_test.go`, `TestSalonRender`. **Diferencias con el plan:** el recargo se agrega solo al delivery; la cuenta por monto no se ofrece (como estaba previsto); las partes iguales pueden diferir del total en céntimos por el redondeo de cada comprobante |
| 5. Descargo por receta | Desplegada | 4d27bdb | Migración 050 (`pos_config.descargo_recetas`, tabla `pos_descargos` turno ↔ movimientos, uno por almacén, en lugar de `pos_turnos.descargo_movimiento_id`). `pos/recetas.go`: `DescargarRecetas` (llamado en `CerrarTurno`; receta activa «Principal» primero; CPE aceptados 01/03 y notas de venta no anuladas; almacén del área, de la caja o de inventarios; `GuardarMovimiento` operación 10, documento 00 TC-turno), `RecalcularDescargo`; `Turno.Descargos`. Web: opción en `/pos/config`, `/pos/turnos/{id}/descargo`. `produccion`: receta de bien no inventariable permitida, sin órdenes. Prueba: `pos/recetas_test.go`. Las notas de crédito del turno no devuelven insumos |
| Consulta de DNI/RUC y comprobante firmado | Desplegada | 1e7b02b | `pos.Cliente` y `UsarConsulta` (Decolecta desde `web.UsarDecolecta`), `/api/pos/cliente`, búsqueda automática en `po_vender`; `facturacion.EmitirOFirmar` firma antes de enviar con el canal directo |
| Envío por caja | Desplegada | (este commit) | Migración 051 (`pos_cajas.envio`: `firmar` por defecto, `enviar`); `EnviarFirmados` al cerrar el turno (opción marcada) y desde el turno; `Turno.PorEnviar`; con NUBEFACT siempre se envía |

---

# Parte D. Proyecto: módulo de hoteles

Estado: **en curso.** El usuario aceptó las propuestas por defecto de D.9. Avance en D.10.

## D.1 Objetivo y alcance

Que un establecimiento de hospedaje (hotel, hostal, apart-hotel, albergue) lleve en contabb su operación diaria, sin un sistema aparte:

- habitaciones, tipos y tarifas por temporada;
- reservas con calendario de disponibilidad y adelantos;
- check-in con el **registro de huéspedes** que exige el reglamento de establecimientos de hospedaje;
- la **cuenta de la habitación (folio)**: las noches, los consumos del restaurante o el bar cargados desde el punto de venta y los servicios
  (lavandería, traslados);
- check-out con la boleta o factura de todo lo consumido, el cobro y el saldo al crédito de una empresa;
- estado de limpieza de las habitaciones;
- reportes: ocupación, tarifa promedio, ingresos por habitación disponible, llegadas y salidas, y la estadística mensual de arribos y
  pernoctaciones.

**Fuera de alcance de la primera versión:** conexión con Booking, Airbnb o Expedia (channel manager), motor de reservas en la web pública,
cerraduras electrónicas y centrales telefónicas. Se diseña para que puedan agregarse después.

## D.2 Lo que se reutiliza (no se rehace)

| Necesidad del hotel | Se resuelve con |
| --- | --- |
| Huésped o empresa que paga | `anexos` (cliente) y la línea de crédito del CRM (`clientes_credito`, `VerificarCredito`) para empresas con convenio |
| Noches y consumos que se facturan al salir | **Órdenes de venta**: cada cargo del folio es una orden de venta del huésped; el check-out las canjea juntas por una boleta o factura (`facturacion.Canjear`, que ya admite varias órdenes del mismo cliente) |
| Consumos del restaurante y del bar | El punto de venta: nuevo documento «Cargo a habitación», que genera la orden de venta del folio en lugar de un comprobante (como la nota de venta de la fase 3) y descuenta el stock al momento |
| Adelantos de reserva y garantías | Los anticipos de la fase 3: abono a la cuenta 122 con el huésped como anexo y aplicación al comprobante cuando se acepta |
| Cobro en recepción | Una caja del punto de venta de la recepción (turnos, arqueo, medios de pago de `pos.MediosPago`, cobranzas al cierre) |
| Comprobante electrónico, asiento, registro de ventas | Facturación tal como está |
| Stock de amenities y minibar | Inventarios; los productos del minibar son productos del catálogo |
| Lavandería, traslados, tours | Productos de tipo servicio del catálogo |

Así el hotel no lleva su propio motor de cobros ni de facturación: lo nuevo es la operación de habitaciones, reservas, estadías y huéspedes.

## D.3 Consideraciones del Perú (verificar antes de programar)

1. **Registro de huéspedes.** El reglamento de establecimientos de hospedaje (D.S. 001-2015-MINCETUR y modificatorias) obliga a llevar el
   registro con, al menos: nombres, nacionalidad, documento de identidad, fecha de ingreso y salida, y habitación. Se lleva en el sistema y se
   imprime o exporta por periodo. **Verificar** los campos vigentes y si debe conservarse en un formato determinado.
2. **Hospedaje a no domiciliados como exportación.** La Ley del IGV considera exportación el servicio de hospedaje (y la alimentación dentro
   del establecimiento) a personas naturales no domiciliadas, con pasaporte, salvoconducto o documento de identidad que exija el país, por
   hasta 60 días calendario en el periodo de 12 meses, acreditando la condición de no domiciliado con la tarjeta andina de migración o el
   pasaporte. El comprobante sale como exportación (tipo de operación de exportación de servicios de hospedaje de no domiciliados, sin IGV).
   **Verificar** el código de tipo de operación de SUNAT y de NUBEFACT, los requisitos documentarios vigentes y cómo va al registro de ventas.
3. **Estadística mensual.** Los establecimientos de hospedaje reportan al MINCETUR los arribos y pernoctaciones por país de residencia o región
   de procedencia. **Verificar** el formulario vigente para generar el reporte con sus columnas.
4. **Recargo al consumo.** Algunos hoteles cobran un porcentaje de servicio sobre consumos; si se usa, es un producto o un porcentaje
   configurable que se agrega al folio. **Verificar** su tratamiento del IGV.
5. **Impuesto a la renta de no domiciliados**: no aplica al huésped; se menciona para no confundirlo con la retención a no domiciliados de
   compras.

## D.4 Modelo de datos (propuesta)

Paquete nuevo `internal/hotel`, prefijo de tablas `hot_`, migraciones desde la **052**. Todas con `licencia_id` y RLS (A.3).

| Tabla | Contenido |
| --- | --- |
| `hot_config` | Por empresa: caja de la recepción (`pos_cajas`), producto de alojamiento (servicio del catálogo), hora de check-in y check-out, cargo por salida tardía, recargo al consumo, almacén del minibar, subdiario si hiciera falta |
| `hot_tipos` | Tipo de habitación: código, descripción, capacidad (adultos, niños), camas, tarifa base por noche, producto de alojamiento propio (opcional) |
| `hot_habitaciones` | Número, piso, tipo, `estado_limpieza` (limpia, sucia, inspeccion, mantenimiento), `bloqueada` (fuera de servicio con motivo y fechas), activo |
| `hot_tarifas` | Tarifa por tipo y rango de fechas (temporada), con nombre (rack, corporativa, OTA), precio por noche con o sin IGV, días de la semana, estancia mínima |
| `hot_reservas` | Número, cliente que reserva (anexo o datos), titular, llegada, salida, adultos, niños, tipo de habitación (y habitación asignada, opcional), tarifa y precio pactado por noche, canal (directo, teléfono, web, agencia), estado (`tentativa`, `confirmada`, `en_casa`, `salida`, `cancelada`, `no_show`), observaciones, usuario |
| `hot_reserva_habitaciones` | Una reserva puede tomar varias habitaciones (grupo): tipo, habitación, huéspedes, precio |
| `hot_estadias` | La ocupación real: reserva (o walk-in), habitación, check-in y check-out reales, precio por noche vigente, empresa que paga (anexo), estado (`en_casa`, `cerrada`) |
| `hot_huespedes` | Ficha del huésped: tipo y número de documento, nombres y apellidos, nacionalidad, país de residencia, fecha de nacimiento, sexo, teléfono, correo, procedencia, profesión, motivo del viaje; datos de no domiciliado (tarjeta andina, fecha de ingreso al país) |
| `hot_estadia_huespedes` | Los huéspedes de cada estadía, con el titular |
| `hot_cargos` | El folio: estadía, fecha hotelera, concepto (`noche`, `consumo`, `servicio`, `ajuste`), descripción, importe, `orden_id` (la orden de venta que lo lleva), `folio` (A huésped, B empresa), anulado con motivo |
| `hot_dias` | Cierre del día hotelero (auditoría nocturna): fecha, usuario, cargos generados; impide cargar dos veces la misma noche |

Cambios en módulos existentes:

- `pos_ventas`: nada nuevo; el «cargo a habitación» del POS es una orden de venta con `hot_cargos.orden_id`.
- `pos.Venta`: documento `DocHabitacion` con la estadía elegida.
- `ordenes_venta`: sin cambios de tabla; el folio sabe qué órdenes son suyas por `hot_cargos`.
- Tipo de operación de exportación en el canje cuando el titular es no domiciliado (ver D.3.2).

## D.5 Flujos

### Reservas y disponibilidad

- **Calendario** de habitaciones por día (filas = habitaciones agrupadas por tipo, columnas = días) con las reservas y estadías como barras;
  vista de disponibilidad por tipo y fecha (cuántas quedan).
- Crear reserva: fechas, huéspedes, tipo, tarifa sugerida según temporada y días, precio pactado, datos del cliente (con la consulta de DNI y
  RUC del POS), adelanto opcional.
- **Adelanto**: se cobra en la caja de recepción como anticipo (122) a nombre del cliente; queda en la reserva y se aplica al comprobante del
  check-out.
- Estados: tentativa (vence si no se confirma), confirmada, cancelada (con política de penalidad opcional), no-show (al cierre del día).
- Sin sobreventa: una habitación no tiene dos estadías o reservas asignadas en las mismas noches; por tipo, la disponibilidad no baja de cero
  salvo permiso.

### Check-in

- Desde la reserva o sin reserva (walk-in): asignar habitación limpia del tipo, registrar huéspedes (búsqueda por documento, consulta RENIEC
  para DNI, ficha nueva para extranjeros), empresa que paga, garantía o adelanto.
- Crea la estadía y marca la reserva en casa.

### Día hotelero y cargos

- **Cierre del día (auditoría nocturna)**: carga la noche a cada estadía en casa al precio vigente (orden de venta con el producto de
  alojamiento), marca no-show las reservas confirmadas que no llegaron, deja las habitaciones ocupadas como sucias para limpieza. Idempotente
  por fecha (`hot_dias`).
- **Cargos desde el punto de venta**: en una caja (restaurante, bar, minibar), «Cargo a habitación» elige la estadía (habitación y titular),
  genera la orden de venta del folio con los productos y su área y almacén (descuenta stock como la nota de venta), imprime el vale de cargo
  para la firma del huésped.
- **Cargos manuales** en recepción: servicios, ajustes, traslados entre folios o habitaciones, anulaciones con motivo y permiso.

### Check-out

- Revisión del folio: noches, consumos, adelantos; división A/B (lo que paga la empresa y lo que paga el huésped); salida tardía.
- Por cada folio: se fija el cliente del comprobante (huésped o empresa), se canjean sus órdenes de venta por **una** boleta o factura con la
  serie de la caja de recepción, se aplica el adelanto, y se cobra el saldo en la caja (medios de pago) o queda al crédito de la empresa (línea
  de crédito del CRM).
- No domiciliado: el comprobante del hospedaje sale como exportación si cumple D.3.2.
- La estadía se cierra, la habitación queda sucia.

### Limpieza

- Tablero de habitaciones por estado (limpia, sucia, inspección, mantenimiento, bloqueada) para el ama de llaves, con cambio de estado y
  asignación de camarera; el check-in solo ofrece habitaciones limpias.

### Reportes

- Llegadas, salidas y en casa del día; habitaciones bloqueadas.
- Ocupación (%), tarifa promedio (ADR), ingreso por habitación disponible (RevPAR) por día y mes, por tipo.
- Registro de huéspedes por periodo (imprimible y exportable).
- Estadística mensual de arribos y pernoctaciones por país de residencia (D.3.3).
- Ingresos por concepto (alojamiento, alimentos, bebidas, servicios) desde las órdenes y comprobantes.

## D.6 Permisos (propuesta)

`hotel` (recepción: reservas, check-in, check-out, cargos), `hotel_config` (habitaciones, tipos, tarifas, configuración), `hotel_limpieza`
(tablero de limpieza), `hotel_anular` (anular cargos del folio). El cobro usa los permisos del punto de venta (`pos`, `pos_credito`).

## D.7 Fases (propuesta)

| Fase | Contenido | Depende de |
| --- | --- | --- |
| H1 | Maestros (tipos, habitaciones, tarifas, configuración) y reservas con calendario de disponibilidad, sin cobro | — |
| H2 | Check-in con registro de huéspedes, estadías, cierre del día con la noche como orden de venta, folio en pantalla | H1 |
| H3 | Check-out: folios A/B, canje de órdenes por comprobante, adelantos como anticipos, cobro en la caja de recepción, crédito de empresa, exportación a no domiciliados | H2 |
| H4 | Cargo a habitación desde el punto de venta y vale de cargo; tablero de limpieza | H2 |
| H5 | Reportes de ocupación, ADR, RevPAR, registro de huéspedes y estadística mensual | H2 |

Cada fase sigue las reglas de C.7: migración propia, pruebas de dominio y de vista, manual nuevo `25-hoteles.md`, permisos en el manual 02,
`go test -p 1 ./...` verde, prueba en el navegador local y bitácora.

## D.8 Puntos técnicos por verificar antes de programar

1. `facturacion.Canjear` toma el cliente de la primera orden: el check-out necesita fijar el cliente del folio (empresa o huésped) antes del
   canje; ver si se actualiza `ordenes_venta.datos` o se agrega un parámetro.
2. Cómo se marca la operación de exportación en `cpe.Comprobante` (campo `Operacion`) y qué espera NUBEFACT y el XML directo para hospedaje a
   no domiciliados.
3. `crm.Cliente.Usado()` cuenta las órdenes sin canjear: las noches y consumos de un huésped de empresa con convenio consumirán su línea de
   crédito mientras esté en casa (es lo esperado, pero debe decirse en la ayuda).
4. Los adelantos de reserva no tienen venta del POS: hay que reutilizar `pos/documentos.go` (anticipo y aplicación) desde el hotel o moverlo a
   un paquete común.
5. Rendimiento del calendario: consulta por rango de fechas con índices en `hot_reservas (empresa_id, llegada, salida)` y `hot_estadias`.

## D.9 Decisiones pendientes del usuario

| # | Pregunta | Propuesta por defecto |
| --- | --- | --- |
| 1 | ¿Las noches se cargan una por una al cierre del día, o todas al check-in? | Una por una al cierre del día (el folio refleja lo consumido; se puede salir antes) |
| 2 | ¿Precios por noche con IGV incluido? | Sí, como se publican al huésped |
| 3 | ¿Se usa folio A/B (empresa y huésped)? | Sí |
| 4 | ¿Recargo al consumo? | No por defecto; configurable |
| 5 | ¿Sobreventa permitida? | No, salvo con permiso |
| 6 | ¿Política de cancelación con penalidad automática? | No en H1; penalidad como cargo manual |
| 7 | ¿El check-out puede emitir varios comprobantes (uno por folio)? | Sí |
| 8 | ¿Se necesita el motor de reservas en la web pública o channel manager pronto? | Después de H5 |

## D.10 Bitácora

| Fase | Estado | Commit | Notas |
| --- | --- | --- | --- |
| Medios de pago extensibles (preparación) | Desplegada | (mismo commit que el envío por caja) | `pos.MediosPago` (código, nombre, en pantalla, con cobranza, cuenta); `Medios`, `NombreMedio` y la lista SQL de medios sin cobranza salen de la tabla |
| H1. Maestros, reservas y calendario | Desplegada | (ver git log) | Migración 052 (`hot_config`, `hot_tipos`, `hot_habitaciones` con bloqueo por fechas y `estado_limpieza` para H4, `hot_tarifas`, `hot_reservas`, `hot_reserva_habitaciones`). Paquete `internal/hotel`: `Config`, `Tipos`, `Habitaciones`, `Tarifas`, `Cotizar` (tarifa más específica por noche con estancia mínima, si no la base), `GuardarReserva` (sin choque de habitación ni bloqueo, capacidad del tipo, disponibilidad por tipo y noche bajo bloqueo consultivo, al editar solo se exige lo que se agrega, precio vacío = promedio cotizado), `Confirmar`, `Cancelar`, vencimiento de tentativas, `Calendario`. Web `internal/web/hotel.go`: `/hotel/calendario`, `/hotel/reservas`, `/hotel/reservas/{id}`, `/hotel/config`, `/api/hotel/cotizar`, `/api/hotel/cliente`; permisos `hotel`, `hotel_config`, `hotel_sobreventa`; manual 25. Pruebas: `hotel/hotel_test.go`, `TestHotelRender`. Decisiones de D.9 aplicadas por defecto (aceptadas por el usuario) |
| H2. Check-in, huéspedes, folio y cierre del día | Desplegada | 1827b90 | Migración 053 (`hot_huespedes` único por documento, `hot_estadias` con una abierta por habitación, `hot_estadia_huespedes`, `hot_cargos` con una noche por estadía y fecha, `hot_dias`). `hotel/estadias.go`: `BuscarHuesped`, `CheckIn` (reserva o walk-in; habitación libre, no bloqueada ni en mantenimiento, sin otra reserva; walk-in revisa disponibilidad), `Estadia`, `EnCasa`, `Llegadas`, `AgregarCargo`, `AnularCargo`, `CerrarDia`, `UltimoDia`; cada cargo es una orden de venta (`facturacion.GuardarOrden`) del pagador, con el precio con IGV convertido a valor con 10 decimales. `hotel.New` recibe `facturacion`. Las estadías sin reserva descuentan disponibilidad y chocan con reservas de su habitación. Web `internal/web/hotel_estadias.go`: `/hotel/recepcion` (también `/hotel`), `/hotel/checkin`, `/hotel/estadias/{id}`, `/hotel/dia`, `/api/hotel/huesped`; permiso `hotel_anular`. Pruebas: `hotel/estadias_test.go`, `web/hotel_render_test.go` |
| H3. Check-out, adelantos y cobro en la recepción | Desplegada | 1827b90 | Migración 054 (`hot_config.caja_id`; `pos_ventas` admite adelantos: `anticipo_doc`, `cliente_doc`, `cliente_nombre`, `aplica_cpe_id`, y el CHECK de documento pasa a uno de cpe, orden o adelanto; `hot_adelantos`; `hot_estadias.checkout_usuario_id`). POS `pos/externos.go`: `TurnoAbierto`, `CobrarAdelanto`, `Facturar` (borrador de otro módulo con la serie de la caja, adelantos descontados, crédito con cuota, envío como la caja) y `emitir` compartido con `Vender`. `Contabilizar` registra los adelantos sin comprobante como anticipo (tipo de documento AN) y `aplicarAnticipos` también aplica los adelantos de otros turnos aplicados a comprobantes del turno. `hotel/salidas.go`: `CobrarAdelanto`, `AdelantosReserva`, `AdelantosEstadia`, `PorFacturar`, `NochesPorCargar`, `CheckOut` (carga noches pendientes, por folio fija el cliente en sus órdenes, `Canjear` en un comprobante y `pos.Facturar`; si falla, `Eliminar` el borrador; cierra la estadía, habitación sucia, reserva en salida). `AnularCargo` rechaza cargos facturados. `hotel.New` recibe `pos`. Web `internal/web/hotel_salidas.go`: `/hotel/estadias/{id}/salida`, acción `adelanto` en reservas y estadías, caja en la configuración, parcial `_hotel.html`. **Exportación a no domiciliados pendiente**: el XML 0202 lleva datos del huésped (catálogo 55, códigos 4000 a 4009) por verificar en la guía UBL de SUNAT y el código de NUBEFACT. Pruebas: `hotel/salidas_test.go`, `TestHotelEstadiasRender` |
| H3b. Exportación de hospedaje a no domiciliados | Desplegada | 0fe8781 | Sin migración propia. `cpe`: `OperacionHospedaje` (202, código propio; UBL 0202), `EsExportacion`, `Hospedaje` (doc, nombre, países ISO, ingreso al país, ingreso y salida, días) y `validarHospedaje` (huésped con documento extranjero, residencia fuera del Perú, 1 a 60 días, todos los ítems 40 sin anticipos). `see/ubl.go`: `hospedaje` agrega a cada línea `AdditionalItemProperty` del catálogo 55 (4009, 4008, 4000, 4007, 4001 con `cbc:Value`; 4002, 4003, 4004, 4006 con `UsabilityPeriod/StartDate`; 4005 con `DurationMeasure` `DAY`), verificado contra el anexo de la R.S. 123-2022 y el catálogo 55 de la R.S. 026-2021. NUBEFACT rechaza la operación (su código no está confirmado). Hotel: `paises.go` (`Paises` ISO 3166 en español, `CodigoPais`), `FolioSalida.Exportacion`, `exportacion` (solo noches, huésped de la estadía con pasaporte u otro, país de residencia reconocido y no Perú, ingreso al país, hasta 60 días) y `exportar` (operación 202, ítems de exportación, datos del huésped) tras `Canjear`; `MoverCargo` cambia un cargo de folio; `ActualizarHuesped` corrige la residencia y el viaje; un adelanto con IGV no se deduce en una exportación. La alimentación incluida queda con IGV (conservador). Pruebas: `see/hospedaje_test.go`, `nubefact/hospedaje_test.go`, `hotel/exportacion_test.go` |
| Penalidad y devolución de adelantos | Desplegada | 0fe8781 | Migración 058 (`hot_config.producto_penalidad`). `hotel/penalidad.go`: `LiquidarAdelantos` (reserva cancelada o no-show; retiene hasta el total: comprobante del producto de penalidad que deduce los adelantos y suma cero; el resto, nota de crédito de cada anticipo con la serie 07 de su letra, tipo 6 o 9; retiro en el turno de la recepción si es en efectivo). Facturación: un comprobante de total cero no lleva cuenta por cobrar y va igual al registro de ventas. Web: acción `liquidar` en la reserva. Pruebas: `hotel/penalidad_test.go` |
| H5b. Formulario T-1 de MINCETUR | Desplegada | 0fe8781 | Migración 058 (`hot_tipos.categoria`, `con_bano`, `plazas`). Estructura verificada en el tutorial del T-1 de MINCETUR (capítulos I a VI). `EstadisticaMensual`: capítulo II por clase (`ClaseT1`: con y sin baño, plazas-cama, arribos, habitaciones-noche, pernoctaciones, tarifa del tipo con más habitaciones en soles), III (`ArribosDia`), IV (no residentes por país con `paisDe`, residentes por región con `RegionDe`), V (`MotivosT1`, `MotivoT1De` por palabras); las habitaciones bloqueadas todo el mes no se ofertan. Check-in y estadía sugieren países, regiones y motivos (`hot_listas`). El capítulo VI (empleo) no se calcula |
| H4. Cargo a habitación desde el POS y tablero de limpieza | Desplegada | 1827b90 | Migración 055 (`pos_cajas.cargo_habitacion`; `hot_habitaciones.camarera`, `limpieza_nota`, `limpieza_cambio`, `limpieza_usuario_id`; el CHECK de `pos_pagos.medio` admite `habitacion`). POS `pos/habitaciones.go`: medio `MedioHabitacion` (sin cobranza, así el cierre no lo canjea ni registra), documento `DocHabitacion` con `Venta.EstadiaID` y `Folio`, interfaz `Habitaciones` (`HabitacionesPOS`, `HabitacionPOS`, `CargarPOS` dentro de la transacción de la venta) que el hotel implementa y el servidor instala con `pos.UsarHabitaciones` (el POS no importa el hotel). `Vender` deja la orden de venta del cliente del folio y, si el folio no la toma, la anula. El turno muestra «cargo a habitación» y el desglose «HA». `hotel/consumos.go`: `HabitacionesPOS`, `HabitacionPOS`, `CargarPOS` (bloquea la estadía), `ValeDeOrden`; `CheckOut` bloquea la estadía al cerrar y se detiene si llegó un cargo sin facturar. `hotel/limpieza.go`: `Limpieza`, `CambiarLimpieza`. El check-in exige habitación limpia y el cierre del día deja sucias las ocupadas. Web: vale en `/pos/ventas/{id}/ticket` (`po_vale.html`), `/hotel/limpieza` (`hot_limpieza.html`), permiso `hotel_limpieza`. Pruebas: `hotel/consumos_test.go`, `TestHotelEstadiasRender`, `po_vender` en `server_test.go` |
| H5. Reportes | Desplegada | 1827b90 | Sin migración. `hotel/reportes.go`: `OcupacionDiaria` y `OcupacionPorTipo` (disponibles = habitaciones activas no bloqueadas ese día; vendidas = noches cargadas no anuladas; ingreso sin IGV de `ordenes_venta_lineas.subtotal`; métodos `Porcentaje`, `ADR`, `RevPAR`), `SumarOcupacion`, `Ingresos` (cargos por concepto y área de los ítems de la orden), `RegistroHuespedes` (estadías que se cruzan con el periodo), `EstadisticaMensual` (arribos por `llegada` en el mes, pernoctaciones por noche cargada y huésped; residente si `pais_residencia` es Perú o vacío, agrupado por `procedencia`; plazas = adultos + niños del tipo). Web `internal/web/hotel_reportes.go`: `/hotel/reportes?vista=ocupacion|ingresos|registro|estadistica`, `&csv=1` descarga CSV con BOM; permiso `hotel_reportes`. **Por verificar**: los grupos exactos del formulario T-1 mensual de MINCETUR (no se pudo leer el formulario en línea). Pruebas: `hotel/reportes_test.go`, `TestHotelReportesRender` |

---

# Parte E. Proyecto: fase T1, tasa del IGV y adelantos con comprobante

Fase transversal (facturación, punto de venta, hotel) que va antes del motor de reservas web y de las mejoras de `mejoras-hotel.md`. Tiene dos
partes independientes, **T1a** y **T1b**, que pueden ir en commits separados.

## E.1 Problema

1. **La tasa del IGV está fija en 18 %.** Las micro y pequeñas empresas de restaurantes, hoteles y alojamientos turísticos tienen una tasa
   especial y temporal (Ley 31556, prorrogada por la Ley 32219). contabb escribe `"18.00"` en:
   - `facturacion/ordenes.go` (por defecto de las órdenes);
   - `pos.Preparar` y el precio en pantalla (`web/pos.go`);
   - las órdenes, comprobantes y cotizaciones nuevas (`web/facturacion.go`, `web/ordenes.go`, `web/crm.go`);
   - el alquiler (`alquileres/facturacion.go`);
   - el hotel (`hotel.cargar` y `valorSinIGV`, que además divide entre 1.18 a mano).

   El cálculo (`cpe.Calcular`), el XML directo (`see/ubl.go`) y NUBEFACT (`porcentaje_de_igv`) ya toman `PorcentajeIGV` del comprobante:
   lo que falta es de dónde sale ese valor.
2. **Los adelantos del hotel y del POS no tienen comprobante.** `pos.CobrarAdelanto` registra el cobro y el cierre lo contabiliza como
   anticipo (122) sin comprobante. En los servicios el IGV nace al percibir la retribución. En los establecimientos de hospedaje nace **incluso
   si el pago es depósito, garantía o arras**, sin el tope general del 3 % (SUNAT, Informe 048-2011). El adelanto de una reserva debe salir
   con su boleta o factura de anticipo, y el comprobante del check-out lo deduce. La deducción ya existe: `cpe.Item.AnticipoRegularizacion`
   con `AnticipoSerie` y `AnticipoNumero`, en el XML, en NUBEFACT y en el asiento con `CtaAnticipos`.

## E.2 Por verificar antes de programar

1. La tasa vigente y su composición. Para 2026, SUNAT publica 8 % de IGV más el IPM, con una tasa aplicable de 10.5 %; otras fuentes dicen
   10 %, y la tasa de 2027 está en trámite. El sistema **no fija tasas legales en el código**: la empresa registra su tasa y su vigencia.
2. Qué operaciones de la MYPE beneficiaria van con la tasa especial: todas sus ventas, o solo las de la actividad. De eso depende si hace
   falta que un producto pueda quedarse con la tasa general (E.4, punto 6).
3. Qué valores de porcentaje acepta SUNAT en el XML (validación del porcentaje de IGV) y NUBEFACT en `porcentaje_de_igv` (10.00, 10.50).
4. Adelanto de un huésped extranjero que al llegar califica como exportación: si el anticipo salió con IGV, cómo se regulariza. Propuesta:
   nota de crédito del anticipo y su importe como pago a cuenta del comprobante de exportación. Confirmar con un contador.
5. El texto vigente del reglamento sobre hospedaje (numeral citado por el Informe 048-2011).

## E.3 Decisiones pendientes del usuario

| # | Pregunta | Propuesta por defecto |
| --- | --- | --- |
| 1 | Al pasar a la tasa especial, ¿se mantiene el precio con IGV de los productos o su valor sin IGV? | Se mantiene el valor; una herramienta opcional recalcula el valor del catálogo y de las listas para conservar el precio con IGV |
| 2 | ¿El adelanto del hotel siempre con comprobante? | Sí, sin opción de desactivarlo en el hotel |
| 3 | ¿Y el adelanto genérico del POS (notas de venta, encargos)? | Opción por caja: «emitir comprobante del adelanto», activada por defecto en las cajas nuevas |
| 4 | ¿Boleta o factura del anticipo? | Factura si el cliente tiene RUC; si no, boleta, igual que en el POS |
| 5 | ¿Qué pasa con los adelantos ya registrados sin comprobante? | Siguen como están y se aplican como hoy; las reglas nuevas valen para los nuevos |

## E.4 T1a. Tasa del IGV por empresa y periodo

**Migración 056.**

- Tabla `tasas_igv`:
  - `licencia_id`, `empresa_id`, `desde` (date), `hasta` (date, nula = vigente);
  - `porcentaje` (`numeric(5,2)`, por ejemplo 10.50) y `base_legal` (texto);
  - RLS como el resto;
  - sin solapes por empresa, validado en Go. Sin `EXCLUDE` con `btree_gist`, para no depender de extensiones; producción es PG14.
- Sin filas, la tasa es 18.00.

**Dominio, en `facturacion`.**

- `TasaIGV(ctx, empresa, fecha) string` devuelve la tasa vigente en una fecha.
- `TasasIGV`, `GuardarTasaIGV` y `EliminarTasaIGV`, con estas validaciones:
  - porcentaje entre 0 y 18;
  - fechas en orden;
  - sin solape;
  - no se cambia ni se borra un tramo que ya tiene comprobantes emitidos.

**La fecha manda.** La tasa es la de la **fecha de emisión** del comprobante, que es cuando nace la obligación en el hospedaje y en la venta
del POS.

1. `facturacion.Canjear`, al fijar la fecha de emisión, pone `PorcentajeIGV = TasaIGV(fecha)`. Las órdenes de venta se recalculan con la
   tasa del día en que se canjean.
2. Toman `TasaIGV(hoy)` como valor por defecto:
   - `facturacion` (ordenes.go:245), `web/facturacion.go`, `web/ordenes.go`, `web/crm.go`;
   - `pos.Preparar` y el precio en pantalla de `web/pos.go`;
   - `alquileres/facturacion.go`.

   El formulario manual sigue permitiendo cambiarla.
3. **Notas de crédito y débito:** toman la tasa del comprobante que modifican, no la del día. En el formulario, al indicar la referencia se
   copia su tasa, y al guardar se avisa si difiere.
4. **Hotel:**
   - `valorSinIGV` divide entre (1 + tasa) con la tasa de la fecha del cargo; desaparece el `118/100`.
   - `hotel.cargar` usa la tasa de la noche.
   - Si la tasa cambia entre la noche y el check-out, `Canjear` recalcula con la tasa nueva y el total con IGV del folio cambia. El check-out
     lo avisa en la revisión del folio.
5. **Registros:** el registro de ventas exacto (`registroExacto`) ya usa los importes del comprobante, sin cambios.
   `contab.syncRegistro` deduce la base de un comprobante manual dividiendo el IGV entre `TasaImpuesto` (18 %). Para un comprobante con otra
   tasa la base sale mal: se documenta que el registro se corrige a mano, como hoy con los casos mixtos. Una mejora posterior podría probar
   las tasas de la empresa.
6. **Productos con la tasa general** (solo si E.2.2 lo exige): marca `tasa_general` en el producto. Un comprobante no puede llevar dos tasas
   de IGV, así que el POS y `Canjear` separarían esos productos en otro comprobante. Se deja fuera de T1a salvo que la verificación lo pida.
7. **Pantalla:** «Facturación → Configuración → Tasa del IGV», con la lista de tramos, alta, edición y baja. Ruta `/facturacion/config`, con
   el permiso `facturacion`, como la configuración actual.
8. **Herramienta opcional (decisión E.3.1):** «Recalcular valores para conservar el precio con IGV» al crear un tramo. Ajusta
   `productos.valor_unitario` y `listas_precios_items.valor_unitario` por el factor (1 + tasa anterior) / (1 + tasa nueva), con 10
   decimales, y muestra antes la lista de cambios.

**Pruebas.**

- `TasaIGV` en los bordes de los tramos y con solapes rechazados.
- `Canjear` con una orden creada al 18 % y canjeada en un tramo especial.
- Venta del POS con tasa especial: totales e IGV.
- Nota de crédito que hereda la tasa.
- Noche del hotel con tasa especial: el precio con IGV publicado se conserva al céntimo.
- XML y JSON de NUBEFACT con el porcentaje especial.
- Vista de la configuración.

## E.5 T1b. Adelantos con comprobante

**POS.**

1. `pos_cajas.adelanto_comprobante` (boolean): el adelanto genérico del POS emite comprobante. Lo pide la decisión E.3.3.
2. `pos.CobrarAdelanto` con comprobante:
   - arma un borrador con el producto de anticipo de la configuración (`facturacion` o `pos`: un servicio del catálogo cuya **cuenta de
     ventas es la de anticipos**, 122). Así el asiento del comprobante abona 122 y el IGV sin cambios en `asiento.go`.
   - lo cobra con el flujo de `pos.Facturar`: serie de la caja, envío o solo firma.
   - guarda `pos_ventas.cpe_id` del anticipo.
   - el cierre del turno ya no lo contabiliza como anticipo sin comprobante; el asiento lo hizo el comprobante.
3. Aplicación: `pos.Facturar` recibe los adelantos con comprobante.
   - Por cada uno agrega al borrador un ítem `AnticipoRegularizacion` con la serie y el número del anticipo y su valor sin IGV.
   - Recalcula: el comprobante final lleva el IGV neto, y su asiento carga 122 por el anticipo (`CtaAnticipos`).
   - Lo que queda por cobrar es el total neto.
   - Los adelantos sin comprobante (los antiguos y los de cajas sin la marca) siguen el camino actual.
4. Reglas:
   - el anticipo y el comprobante final van al mismo cliente (documento), con el mismo tipo (factura con factura, boleta con boleta) y la
     misma moneda;
   - no se aplica un anticipo anulado o con nota de crédito.

**Hotel.**

5. `hotel.CobrarAdelanto` siempre con comprobante. El cliente es quien paga la reserva o el folio. El vale muestra el número del
   comprobante.
6. Check-out:
   - los adelantos de la reserva y de la estadía se aplican como `AnticipoRegularizacion` en el folio que corresponde;
   - si un folio no alcanza, el sobrante queda para el otro folio o se devuelve con una nota de crédito (cargo manual con permiso);
   - el folio de exportación (H3b) no deduce adelantos con IGV: se aplican en el otro folio o se devuelven.
7. Cancelación con penalidad: el anticipo cubre la penalidad (comprobante de la penalidad que deduce el anticipo). El resto se devuelve con
   una nota de crédito.

**Migración 057** (hecha): `pos_cajas.adelanto_comprobante`, `pos_ventas.cpe_id` del anticipo y el producto de
anticipo en la configuración.

**Pruebas.**

- Adelanto con boleta: comprobante, asiento con 122 e IGV, turno.
- Check-out que deduce dos adelantos: totales, XML con `PrepaidPayment`, NUBEFACT con `anticipo_regularizacion`, asiento balanceado.
- Adelanto mayor que el folio.
- Adelanto antiguo sin comprobante aplicado como hoy.
- Cancelación con penalidad.

## E.6 Documentación

- Manual de facturación: la tasa del IGV.
- Manual 23: el adelanto con comprobante en la caja.
- Manual 25: los adelantos del hotel y el aviso de cambio de tasa.
- Manual 02: sin permisos nuevos.
- README y bitácora E.7.

## E.7 Bitácora

| Fase | Estado | Commit | Notas |
| --- | --- | --- | --- |
| T1a. Tasa del IGV por empresa y periodo | Desplegada | c3ba0f0 | — | Migración 056 (`tasas_igv`: desde, hasta nula = vigente, porcentaje, base legal; RLS). `facturacion/tasas.go`: `TasaGeneral`, `TasaIGVEn` (con pool o transacción), `TasaIGV`, `TasaHoy`, `TramosIGV` (con los emitidos de cada tramo), `GuardarTramoIGV` (sin solapes bajo bloqueo 7160; un tramo con emitidos no cambia de porcentaje ni deja fuera sus comprobantes; no se crea sobre emitidos a otra tasa, salvo notas), `EliminarTramoIGV`, `tasaReferencia` (la nota toma la tasa del comprobante que modifica, en `Guardar`), `RecalcularValores` (vista previa o aplicación sobre productos y listas gravados en soles). Usan la tasa: `calcularOrden`, `Canjear` (tasa de la fecha del canje), `Copiar`, `pos.Preparar`, el precio en pantalla del POS, los formularios de comprobante, orden y cotización, los alquileres (`TasaIGVEn` con su transacción) y el hotel (`valorSinIGV` con la tasa de la noche). Compras sigue con 18 % por defecto (es la tasa del proveedor). Web: sección «Tasa del IGV» en `/facturacion/config`, `POST /facturacion/tasas`, `/facturacion/tasas/{id}/eliminar`, `/facturacion/tasas/recalcular` (`fac_recalcular.html`). Pruebas: `facturacion/tasas_test.go`, `pos/tasa_test.go`, `hotel/tasa_test.go`, `TestTasasIGVRender`. Pendiente E.2: confirmar la tasa vigente, el alcance por operación y los porcentajes que aceptan SUNAT y NUBEFACT |
| T1b. Adelantos con comprobante | Desplegada | c3ba0f0 | — | Migración 057 (`hot_config.producto_anticipo`; el CHECK `pos_ventas_documento` admite una venta con comprobante y `anticipo_doc`). POS `pos/externos.go`: `CobrarAdelanto` devuelve `Resultado`; con `Adelanto.Producto` emite el comprobante de anticipo (`Preparar` con el producto, `valorParaTotal` busca el valor en céntimos que da el total exacto o propone los más cercanos, `fac.Guardar` y `Facturar` con `Cobranza.Anticipo`, que deja `anticipo_doc` y el cliente en la venta); sin producto, el adelanto sin comprobante de antes. `Facturar` llama a `deducirAdelantos`: los adelantos con comprobante se agregan como ítems `AnticipoRegularizacion` (valor gravado, serie y número; exige emitido, mismo tipo y cliente) y los antiguos se restan de lo cobrado; `ValidarAdelantos` lo revisa antes de emitir. `Contabilizar` trata la venta de un adelanto con comprobante como venta (cobranza contra su cuenta por cobrar). Facturación `asiento.go`: un ítem con la cuenta de anticipos abona 122 con el cliente (`anexoDeCliente`) y el número del comprobante; la regularización carga 122 con el número del anticipo; `validarCuentasVentas` admite la cuenta de anticipos en un ítem. Hotel: `productoAnticipo` (servicio gravado activo con la cuenta de anticipos de la facturación), `CobrarAdelanto` exige el producto y devuelve `pos.Resultado`; `CheckOut` valida los adelantos antes de facturar; la lista muestra el comprobante con enlace al ticket. **Cambios respecto del plan**: el POS genérico no tiene pantalla de adelantos, así que no se agregó `pos_cajas.adelanto_comprobante` (E.3.3); la penalidad por cancelación y la devolución con nota de crédito (E.5.7) se hicieron después (ver Parte D, «Penalidad y devolución de adelantos»). Pruebas: `TestCheckOut` (rehecha), vistas en `hotel_render_test.go` y `server_test.go` |
| T1c. Tasa general por producto y anticipos por el envío directo | Desplegada | e7fdcde | **Pruebas en el beta de SUNAT** (`see/*_beta_test.go`, con `CONTABB_SUNAT_BETA=1`): dos tasas de IGV en un comprobante se rechazan (3068: el tributo 1000 no se repite en los totales; 3462: la misma tasa en todas las líneas y vigente); la tasa vigente aceptada hoy es 18 % o 10.5 % (10 %, 8 % y 12 % se rechazan). Por eso no hay tasa por línea: migración 059 (`productos.tasa_general`), `facturacion.TasaComprobante` (la general si todos los gravados son de tasa general, la de la empresa si no, error si se mezclan) en `calcularOrden`, `Canjear`, `Copiar`, `pos.Preparar`, el precio en pantalla del POS y los cargos del hotel; `RecalcularValores` deja fuera los de tasa general. **Anticipos en el envío directo** (antes rechazados): `see/ubl.go` envía `LineExtensionAmount` con la base de los anticipos, `TaxInclusiveAmount` con su total y `PrepaidAmount`; el documento relacionado es 02 (factura) o 03 (boleta) del catálogo 12; aceptado en el beta en factura, boleta, deducción parcial y comprobante de total cero. Pruebas: `TestTasaGeneralProducto`, `TestTasaGeneralPOS`, `TestBetaAnticipo` |
| H6. Edades, adicionales y noches congeladas | Desplegada | 08b2753 | Migración 060 (`hot_config.edad_nino_desde`, `edad_adulto_desde`, `infante_aforo`; `hot_tipos.max_adicionales`, `aforo_maximo`, `max_infantes`, precios de adulto, niño e infante adicional; `hot_reserva_habitaciones.edades`; `hot_reserva_noches` con la base y el adicional de cada noche). `hotel/ocupacion.go`: `Ocupantes`, `Config.ClaseEdad`, `Clasificar`, `Edad`, `LeerEdades`, `Tipo.Acomodar` (adultos a plazas de adulto, niños a las de adulto libres y luego a las de niño, el resto adicional hasta `MaxAdicionales`, aforo y cunas). `CotizarOcupacion` (noche = tarifa + adicionales; `Cotizar` es la ocupación base). `GuardarReserva` valida con `Acomodar`, cotiza con la ocupación y congela las noches (precio a mano: «pactado» en todas); `cargarNoche` carga la noche congelada; `CheckIn` valida la ocupación por la fecha de nacimiento. La estadística mensual cuenta las llegadas por edad. Web: configuración, tipos, edades en la reserva, `/api/hotel/cotizar` con `adultos` y `edades`. Pruebas: `hotel/ocupacion_test.go` (tabla de casos de 1.3 y noches congeladas) |
| H7. Planes tarifarios, políticas de cancelación y restricciones | Desplegada | 0499867 | Migración 061 (`hot_planes` con ajuste en % e importe sobre el rack, `incluye` y política; política del rack en `hot_config`; `hot_tarifas.plan_id` y precios de adicionales por temporada; `hot_restricciones` con cerrado, CTA, CTD y estancia mínima y máxima; `hot_reserva_habitaciones` con el plan y la política congelada; `hot_reserva_noches.ajuste`; `hot_reservas.penalidad`). `hotel/planes.go`: `Politica` (porcentajes y noches en centésimos, `PenalidadPara`, `Adelanto`, `Texto`), `Plan.Ajuste` (un solo nivel sobre el rack, redondeo al céntimo, nunca bajo cero), `GuardarPlan`, `Restriccion`, `RevisarRestricciones`. `CotizarPlan` (temporada propia del plan sin ajuste; si no, noche del rack con adicionales de la temporada y ajuste); `CotizarOcupacion` es el rack. `GuardarReserva` congela el plan y su política y revisa las restricciones en reservas nuevas, fechas cambiadas o tipos agregados (el permiso de sobreventa las pasa); `Confirmar` exige el adelanto de la política; `Cancelar` y el no-show del cierre guardan la penalidad, que se propone al liquidar los adelantos. Web: planes, restricciones y política del rack en la configuración, plan por habitación en la reserva, `/api/hotel/cotizar` con `plan`, `politica` y `aviso`. Pruebas: `TestPolitica`, `TestPlanesRestricciones`. Pendiente para H8: componentes incluidos (desayuno) como líneas propias |
| H8. Paquetes y promociones | Desplegada | 0499867 | Migración 062 (`hot_paquetes` con plan y precio por noche opcional, `hot_paquete_componentes` con producto, cantidad, frecuencia noche o estadía, por habitación/adulto/niño/huésped, alimentación y centro de costo; `hot_promociones` de código, anticipada, última hora y estancia larga, con ventanas, tipos y planes `integer[]`, cupo y acumulable; `hot_reservas.codigo_promocional`; `hot_reserva_habitaciones.paquete_id`; `hot_reserva_noches.descuento`; `hot_reserva_promociones` y `hot_reserva_componentes` con `cargo_id`; conceptos de cargo `paquete` y `alimentacion`). `hotel/paquetes.go`: `GuardarPaquete`, `componentes` (precio del catálogo con IGV), `repartir` (NIIF 15, residuo a la última noche), `Promocion.Aplica`, `descuentos` (la estancia larga reparte las noches gratis entre todas), `aplicarPromociones` (gana la mayor o la suma de las acumulables; ninguna noche baja de 0.01). `CotizarPedido` (`Pedido` con paquete, código, fecha de reserva y reserva propia para el cupo); `CotizarPlan` lo usa sin código. `GuardarReserva` congela componentes y promociones (el paquete va siempre a su cotización); `cargarNoche` carga la noche neta del descuento (en la descripción) y `cargarComponentes` cada componente como línea propia con su centro de costo; la exportación admite `alimentacion`. Web: paquetes y promociones en la configuración, paquete por habitación y código promocional en la reserva, `/api/hotel/cotizar` con `paquete`, `codigo` y `reserva`. Pruebas: `TestAplicarPromociones`, `TestRepartir`, `TestPaquetesPromociones` |
| H9a. Tipo de cambio del hotel, planes en dólares y reservas con moneda | Desplegada | 0499867 | Decisiones del usuario: moneda por plan (el rack en soles; un plan en USD no se deriva del rack), conversión al TC del hotel (manual por día o margen sobre SUNAT; asientos, registro e IGV siempre al de SUNAT), una moneda por reserva, caja en dos monedas (H9c), adelanto y comprobante final en la misma moneda (H9d), diferencia de cambio realizada al cobrar en 776/676 configurables (H9b). Migración 063 (`hot_config.margen_compra`, `margen_venta`; `hot_tipos_cambio`; `hot_planes.moneda`; `hot_reservas.moneda`; `hot_cargos.moneda_origen`, `importe_origen`, `tc_origen`). `hotel/moneda.go`: `TipoCambio` (`ASoles` a la venta, `ADolares` a la compra), `TipoCambioHotel`, `conMargen` (tres decimales); `facturacion.TipoCambioSUNAT`. `CotizarPedido` en USD solo con temporadas propias del plan y sus adicionales en USD (sin paquetes). `GuardarReserva` exige planes en la moneda de la reserva; `Confirmar` compara el adelanto en soles al TC del hotel; `cargarNoche` convierte las noches en USD a soles y guarda el original. Pendiente: H9b (contabilidad con diferencia de cambio), H9c (caja del POS en dos monedas), H9d (folio y comprobante en USD, adelantos en USD con nota de crédito, beta de SUNAT). Pruebas: `TestConMargen`, `TestPlanEnDolares` |
| H9b. Diferencia de cambio realizada | Desplegada | 0499867 | Migración 064 (`empresas.cta_dif_cambio_ganancia`, `cta_dif_cambio_perdida`; `comprobante_lineas.mn_fijo`). `localization.ReglasRegistro.DifCambioGanancia`/`DifCambioPerdida` (PE: 776101 y 676101). `contab.LineInput.MN`: soles fijados de una línea de un asiento en dólares (con `Importe` 0, la línea de diferencia); con soles fijados el asiento debe cuadrar en soles tal cual y no se aplica `balanceRounding`. `contab/cambio.go`: `CuentasDifCambio` (de la empresa o de la localización; deben existir e imputar), `GuardarCuentasDifCambio`, `saldoDocumento`, `CuadrarCambio` (cada línea que cancela el saldo de un documento registrado en dólares toma sus soles históricos, todos si cancela el saldo; la diferencia va a ganancia al haber o pérdida al debe). `crm.Cobrar` la aplica a las cobranzas en dólares. Web: cuentas en **Empresa**; un asiento con soles fijados no se edita desde el formulario genérico. Pendiente: aplicarla en los pagos de tesorería en dólares si se pide, y el ajuste mensual de cierre (NIC 21) como fase aparte. Pruebas: `TestCuadrarCambio`, `TestCobroEnDolares` |
| H9c. Caja del POS en dos monedas | Desplegada | 0499867 | Decisiones del usuario: todos los medios en dólares (efectivo a la caja en ME, tarjeta y transferencia a cuentas bancarias en ME; Yape/Plin solo soles), un tipo de cambio comercial por empresa compartido por el hotel y el POS, vuelto en la moneda del cobro con su equivalente en soles y elección del cajero. Migración 065 (márgenes del TC en `empresas`, `hot_tipos_cambio` renombrada `tipos_cambio_comercial`; `comprobante_lineas.us_fijo`; `pos_cajas.cta_efectivo_me`; `pos_config` cuentas de tarjeta y transferencia en ME; `pos_turnos.fondo_usd`, `contado_usd`, `diferencia_usd_comprobante_id`; `pos_ventas.recibido_usd`; `pos_pagos.moneda`, `importe_moneda`, `tc`, `vuelto`, `vuelto_moneda` y medios `efectivo_usd`, `tarjeta_usd`, `transferencia_usd`; `pos_movimientos.moneda`; `cobranzas.moneda_caja`, `importe_caja`, `vuelto`). `facturacion/cambio.go`: `TipoCambio` (`ASoles`, `ADolares`, `ValorDolares` a la compra), `TipoCambioComercial`, márgenes; `hotel.TipoCambio` es un alias. `contab.LineInput.US` (dólares fijos en un asiento en soles; `balanceRounding` no los toca), `LineaME`, `CuadrarSoles`. `crm.Cobranza.MonedaCaja/ImporteCaja/Vuelto/CuentaVuelto`. `pos/monedas.go`: `CobroMonedas` (dólares a la compra; vuelto en dólares solo de dólares y si los soles no pasan lo debido; vuelto en soles primero de los soles y el resto «cruzado» en el pago en dólares), `insertarPagos`, `tcPara`; `Resumen.EfectivoEsperadoUSD`, `DiferenciaUSD`, `VueltoSoles`; `diferenciaCaja` por moneda; `Contabilizar` y `anticipo` en dólares con diferencia de cambio. Web: sección compartida `_tipo_cambio.html` en hotel y POS, función de plantilla `usdMedio`, vuelto en la pantalla de venta, el check-out y el adelanto. Pendiente: H9d (comprobante en USD). Pruebas: `TestCobroMonedas`, `TestCajaDosMonedas` |
| Corrección de H3b (exportación de hospedaje) | Desplegada | a019aef | **Probado en el beta de SUNAT** (`see/dolares_beta_test.go`): la operación 0202 no se acepta en boleta (3206, catálogo 51) y exige el país de emisión del documento del huésped (3138, concepto 4000). Ahora `validarHospedaje` exige factura y `PaisPasaporte`; `exportacion` lo toma de la nacionalidad (`CodigoPais`, con gentilicios en `otrosNombres`); el check-out exige la serie de facturas de la caja y `exportar` emite factura con ella. El mismo beta aceptó: factura y anticipo en dólares, su deducción, nota de crédito en dólares, 0202 en factura en dólares y en soles, y (sin validar la coherencia) un anticipo en dólares deducido en soles: la regla de misma moneda la impone contabb |
| H9d1. Venta en dólares en el POS | Desplegada | ac97384 | Decisiones del usuario: precios en soles a la compra del TC comercial (los productos con precio en USD, a su precio y solo en USD); los soles que pagan un comprobante en USD valen la venta; vuelto en soles permitido aunque se pague solo con dólares (los dólares pagan primero, los que sobran se devuelven en soles a la compra, del cajón de soles); solo al contado (crédito, notas de venta y cargo a habitación en soles). Migración 066 (`pos_ventas.moneda`; `pos_pagos.importe_moneda` siempre, también en soles). `Venta.Moneda`, `Adelanto.Moneda`; `Preparar` convierte con `EnDolares` (diez decimales) y pone el TC de SUNAT (venta) en el comprobante; `CobroEn` (`cobroDolares`); `tcPara` por moneda. `Resumen.PorMedio` en soles y `PorMedioMoneda` en dólares por la moneda del dinero; `Turno.TotalUSD`; `VentaFila.Moneda`; `Desglose.Moneda`; `VentasPorArea` convierte los USD a soles al TC del comprobante. `Contabilizar` agrupa también por la moneda de la venta; `crm.Cobranza` admite documentos en US con dinero en MN (`caja.MN` fijo) o en US con vuelto en soles (`MonedaCaja` US, línea de vuelto con MN fijo). `anticipo` y `aplicarAnticipos` en US con `CuadrarCambio`. `deducirAdelantos` exige la misma moneda; `ValidarAdelantos` recibe la moneda (el hotel pasa PEN hasta H9d2). Web: selector de moneda en la pantalla de venta, precios y vuelto en US$ en `app.js`, totales por moneda en el turno. Nota: al aplicar un adelanto en USD, el anticipo (compra de SUNAT del día del cobro) y el comprobante (venta de SUNAT de su día) dejan una diferencia de cambio; CINIIF 22 la trataría como ajuste del ingreso (revisar con el ajuste NIC 21). Pendiente: H9d2 (hotel). Pruebas: `TestCobroDolares`, `TestVentaEnDolares` |
| H9d2. Folio del hotel en dólares | Desplegada | 5cc3746 | Decisiones del usuario: cargos en soles a la compra del TC comercial del check-out (las noches de reservas en USD a su `importe_origen`); el adelanto en otra moneda que el comprobante se libera con nota de crédito y su dinero vale con las reglas de la caja (USD a la compra en PEN, PEN a la venta en USD); el exceso sale como vuelto de la caja; la devolución en efectivo de adelantos (también al liquidar) sale del cajón de su moneda y se contabiliza contra la nota con diferencia de cambio. Migración 067 (`pos_movimientos.cpe_id`, `comprobante_id`). `Movimiento.CpeID`; `Contabilizar` llama a `devoluciones` (cuenta por cobrar de la nota contra la caja de su moneda, `CuadrarCambio`; espera si la nota no tiene asiento). `pos.Cobranza.Liberado` (efectivo por moneda) y `Liberar` (callback tras validar el cobro, antes de guardar); `conLiberado` suma por medio y, sin nada escrito, completa en efectivo de la moneda del comprobante. Hotel: `FolioSalida.Moneda` (por defecto `Estadia.Moneda`), `aDolares` convierte el borrador del canje (líneas en el orden de las órdenes) y pone el TC de SUNAT; `Cargo.MonedaOrigen/ImporteOrigen`; `Adelanto.Moneda`, `Saldos` (por moneda) en `PorAplicar`; `CobrarAdelanto` recibe la moneda; `separarAdelantos`, `liberables`, `liberar`; `notaDevolucion` lleva el TC del adelanto; `LiquidarAdelantos` por moneda (penalidad de una sola moneda, en ella; `Liquidacion.Moneda`, `Devuelto Saldos`; un retiro por nota con `CpeID`); `Confirmar` compara en la moneda de la reserva. Corrección en `facturacion.provision`: la línea de anticipos de una nota de crédito lleva el documento del comprobante que modifica (antes, el de la nota, y el anticipo quedaba abierto por documento). Nota: una noche de US$ 100.00 sale en US$ 100.01 por el IGV redondeado en la línea (igual que ciertos importes en soles). Pruebas: `TestCheckOutDolares`, `TestLiquidarDolares` |
| H10. Motor de reservas web | Desplegada | 4aff005 | Decisiones del usuario: retención de 30 minutos (configurable) para reservas que piden adelanto; sin pasarela, constancia de pago en la página privada de la reserva (no en una orden de venta); promociones no acumulables (gana la mayor, como en recepción); libro de reclamaciones por enlace configurable (obligatorio para activar); se venden en la web solo el rack si se marca y los planes y paquetes marcados. Migración 068 (`hot_config.web_*`, `hot_planes.web`, `hot_paquetes.web`, `hot_reservas.enlace/retenida_hasta/consentimiento`, `hot_reserva_pagos` con RLS). `hotel/web.go`: `Web`, `ConfigWeb`, `GuardarWeb` (código público aleatorio), `HotelWeb`, `BuscarWeb` (tipos libres todas las noches, `Acomodar`, `RevisarRestricciones`, `CotizarPedido` por tarifa web en la moneda buscada; equivalente en soles a la venta del hotel), `ReservarWeb` (claves tipo:plan:paquete validadas contra las tarifas web, `GuardarReserva` con usuario 0 y canal web, precio del servidor; enlace de 24 bytes, `retenida_hasta` si pide adelanto), `ReservaWebPorEnlace`, `RegistrarConstancia` (quita la retención), `Constancias`, `ArchivoConstancia`, `RevisarConstancia`; `vencerTentativas` cancela las retenciones vencidas y se llama también en `GuardarReserva`; `Reserva.TotalLinea`. Web: `/p/hotel/{lic}/{codigo}` (búsqueda por GET, reserva por POST con `mismoOrigen`, campo trampa `sitio`, 5 reservas por IP y hora) y `/p/hr/{lic}/{token}` (página privada con la constancia); correo al huésped con `CuentaCorreo`; sección «Reservas por internet» en la configuración, casilla web en planes y paquetes, constancias en la reserva. Sin consulta pública de DNI/RUC (evita abuso de la API de pago). Pruebas: `TestReservaWeb`, `TestHotelWebRender` |
| H11. Calendarios iCal de las OTA | Desplegada | 6b1fe1d | Decisiones del usuario: un calendario por habitación (no por tipo); el evento importado es una reserva confirmada en el canal nuevo `ota`, asignada y sin precio, que se mueve y se cancela (sin penalidad) con su evento; lectura cada 15 minutos más «Sincronizar ahora»; la interfaz de canal y la cola de salida (outbox) quedan para cuando se elija el channel manager certificado. Migración 069 (`hot_calendarios` con RLS, `hot_reservas.calendario_id/uid` con índice único parcial, canal `ota`). `hotel/ical.go`: `CanalICal`, `CanalesICal`, `GuardarCanalICal` (token de 24 bytes; la OTA por https), `EliminarCanalICal`, `ExportarICal` (400 días; noches cerradas por reserva, estadía, bloqueo y reservas del tipo sin asignar repartidas entre las habitaciones libres en su orden; excluye las reservas del mismo calendario), `leerICal` (líneas plegadas, fechas o fechas y horas UTC llevadas a Perú, sin las canceladas), `descargar` (cliente con `soloPublicas`: rechaza direcciones privadas, locales y de metadatos; 4 MB; reemplazable en pruebas), `SincronizarCanalICal` (eventos nuevos desde hoy, movidos, desaparecidos; choques y sobreventa en el resultado; un error de lectura vuelve como `ValidationError`), `SincronizarCanalesICal` y `Sincronizador` (cada 5 minutos, los no leídos en 14). `GuardarReserva` con `calendario` (no exportado): sin cotización ni restricciones, noches al precio de la línea, nace confirmada. `Reserva.Calendario`. Web: `/p/ical/{lic}/{token}.ics` (`hotICal`), sección en la configuración del hotel, aviso en la reserva. Prueba: `TestICal` |
| H12. Reportes por segmento | Desplegada | 16b62e4 | Decisiones del usuario: solo noches cobradas (como ocupación); una pestaña «Segmentos» con selector canal / plan / paquete / promoción; al paquete se le atribuyen la noche y sus componentes (`paquete`, `alimentacion`), no los consumos; las estadías sin reserva son «Sin reserva (walk-in)» por canal y «Tarifa del hotel» por plan (igual que el plan «Rack» sin `plan_id`). Sin migración. `hotel/reportes.go`: `CortesSegmento`, `Segmento` (`ADR`, `Total`, `Participacion`), `Segmentos` (un registro por cargo y promoción; descuento de `hot_reserva_noches` llevado a soles con `tc_origen` y sin IGV por la razón valor/importe del cargo; con promociones acumulables la noche cuenta en cada una con su parte del descuento y una vez en el total). Web: vista `segmentos` en `hotReportes` con CSV `hotel-segmentos-{corte}-…`. Pruebas: `TestSegmentos`, caso en `TestHotelReportesRender` |
