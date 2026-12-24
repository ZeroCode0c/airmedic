# Arquitectura

[English](ARCHITECTURE.md) · **Español**

Este documento explica cómo obtiene airmedic sus datos, cómo los convierte en un diagnóstico y
hacia dónde va. Está pensado para quien contribuya y para quien quiera revisar el razonamiento que
hay detrás de un hallazgo.

## El problema: depender de herramientas hechas para personas

La versión 1 (Node.js) obtenía casi todo ejecutando herramientas del sistema y leyendo su texto:
`nmcli`, `iw`, `ping`, `netsh`, `networksetup`, `system_profiler`. Eso tiene tres costes.

- **Es frágil.** La salida cambia con el idioma y la versión. Windows traduce los campos de `netsh`
  («Signal» pasa a «Señal»), `ping` escribe `time=`, `tiempo=` o `Zeit=`, y Apple quitó `airport` en
  macOS 14.4 sin sustituto en la línea de comandos.
- **Pierde información.** Las herramientas redondean y transforman para las personas. `nmcli` da un
  porcentaje de señal, no dBm. Las herramientas habituales ni siquiera muestran los contadores de
  reintentos ni el tiempo de ocupación del canal.
- **Los fallos son ambiguos.** Una salida vacía puede significar «no instalada», «sin permiso»,
  «tiempo agotado» o «el driver no lo soporta». La versión 1 convertía varios de esos casos en
  números: una señal desconocida pasaba a 0 dBm («Excelente»), y un router que ignoraba el ping
  contaba como rápido.

## La decisión: reescribir en Go

Se valoraron tres caminos:

| Opción | A favor | En contra |
|--------|---------|-----------|
| Seguir con Node y añadir un binario nativo auxiliar que hable JSON | El cambio más pequeño | Dos lenguajes, dos builds y un protocolo que versionar |
| Seguir con Node y llamar a las API nativas por FFI (`koffi`) | Un solo lenguaje | Netlink y Objective-C por FFI son incómodos y frágiles |
| **Reescribir en Go** | Un binario estático por SO; bibliotecas maduras para netlink (`mdlayher/wifi`), D-Bus (`godbus`), ICMP (`x/net/icmp`) y llamadas al sistema de Windows (`x/sys/windows`); `embed` para el panel; fácil de empaquetar con Nix | Reescribir el servidor, la i18n y los tests |

El proyecto era lo bastante joven como para que reescribirlo saliera barato, así que ganó Go. El
panel en Svelte no cambió: se compila una vez y se incrusta con `go:embed`.

## Capas

```
adquisición (por plataforma)  →  measure.M[T]  →  experimentos  →  diag.Diagnose  →  hallazgos  →  CLI / JSON / panel
```

### 1. Adquisición

Cada plataforma prueba sus backends en orden, de mejor a peor. Las herramientas de texto son el
último recurso.

| Dato | Linux | macOS | Windows |
|------|-------|-------|---------|
| Identidad, escaneo | NetworkManager (D-Bus) → `nmcli` → BSS de nl80211 | `airport` → `system_profiler` → `networksetup` / `ipconfig` | `netsh` |
| Señal | StationInfo de nl80211 → `/proc/net/wireless` → `iw link` → porcentaje de NM (*estimada*) | `airport` / `system_profiler` | porcentaje de `netsh` (*estimada*) |
| Ocupación del canal, ruido | survey de nl80211 → `iw survey dump` | — | — |
| Reintentos | contadores de estación de nl80211 (dos lecturas) → `iw station dump` | — | — |
| Contraseñas | `GetSecrets` de NM (polkit) → `nmcli` | `security` (Llavero) | `netsh … key=clear` |
| Rutas, contadores, ARP | `/proc/net/{route,dev,arp}` → `ip` | `route`, `netstat`, `arp` | `route print`, `netstat`, `arp` |
| Configuración DNS | `/run/systemd/resolve/resolv.conf`, `/etc/resolv.conf` → `resolvectl`; cambio por `Update` + `Reapply` de NM por D-Bus → `nmcli` | `scutil`, `networksetup` | PowerShell / `ipconfig`, `netsh` |
| Latencia | Eco ICMP propio en un socket de datagramas sin privilegios (`udp4`) → binario `ping`; tiempo de conexión TCP propio | igual | igual |
| Tiempos de DNS | Consultas propias con `net.Resolver` apuntando a cada servidor | igual | igual |

Cada fuente tiene un nombre estable (`networkmanager`, `nl80211`, `nmcli`, `iw`, `proc`, `icmp`,
`ping`, `tcp`, `netsh`, `airport`, `system_profiler`…).

Cambiar el DNS por D-Bus lee la configuración de la conexión *y sus secretos* antes de llamar a
`Update`. Así nunca se pierde la contraseña Wi-Fi, y `Reapply` cambia el DNS sin desconectar.

### 2. Mediciones

Cada valor es un `measure.M[T]`:

| Tipo | Significado |
|------|-------------|
| `measured` | Directo de la radio, del kernel o de la red |
| `estimated` | Derivado; `basis` dice cómo (p. ej. «porcentaje de señal de NetworkManager convertido a dBm») |
| `unavailable` | Sin valor, causa desconocida |
| `unsupported` | El driver, el SO o el backend no lo pueden dar |
| `denied` | Permisos insuficientes (polkit, Localización en macOS, administrador) |
| `timeout` | El destino o el backend no respondieron a tiempo |
| `failed` | Error al obtenerlo (la herramienta falló o su salida no se pudo leer) |
| `skipped` | No se intentó (`--no-speed`, sin `--deep`, sin Wi-Fi) |

Cada medición guarda también `source`, `method` (`StationInfo`, `udp4 echo`, `tcp connect :53`,
`survey delta 1s`…), cuándo se tomó y cuánto tardó.

`SameOrigin(a, b)` indica si dos mediciones se obtuvieron del mismo modo, para que `compare` avise
cuando una diferencia refleja el método y no la red.

### 3. Experimentos

Algunas preguntas necesitan un experimento controlado, no una sola lectura:

- **Latencia bajo carga (bufferbloat).** Se mide el tiempo de conexión TCP a `1.1.1.1:443` en
  reposo, durante la bajada y durante la subida, siempre con la misma sonda. Solo cuenta un
  aumento.
- **Comparación de DNS.** Se cronometra el resolutor del sistema frente a 1.1.1.1, 8.8.8.8 y 9.9.9.9
  con nombres aleatorios, para que la caché no ayude. NXDOMAIN cuenta como respuesta.
- **Contadores de radio.** La ocupación del canal y los contadores de estación se leen dos veces,
  con un segundo de diferencia, durante la bajada cuando la hay. Los contadores absolutos desde que
  arrancó el driver dicen poco.

ICMP y TCP **se guardan como mediciones separadas** y nunca se sustituyen uno por otro. Prueban
hipótesis distintas: un router que descarta el ping pero acepta una conexión TCP está filtrando,
no caído. Una red que responde al ping pero bloquea TCP 443 apunta a un cortafuegos, un proxy o un
portal cautivo.

### 4. Diagnóstico

`diag.Diagnose(report) []Finding` es una **función pura**: sin E/S, sin reloj y sin azar. Eso es lo
que hace funcionar `analyze`: un informe guardado, de cualquier máquina, vuelve a dar los mismos
hallazgos, y una versión nueva de las reglas se puede probar contra informes antiguos. Un test de
propiedades comprueba que serializar un informe y volver a diagnosticarlo no cambia nada.

Un hallazgo es:

```json
{ "code": "gateway_icmp_filtered", "severity": "info", "confidence": "high",
  "evidence": { "gateway": "192.0.2.1", "tcpMs": 4.6 } }
```

- **`code`** es estable. Es la clave de las traducciones (`doctor.f.<code>`, `.why`, `.fix`) y la
  que usa `compare`.
- **`confidence`** baja cuando un dato era estimado o faltaba un método.
- **Las mediciones omitidas** nunca generan hallazgos.

Todos los umbrales están en una sola tabla (`diag.T`), para que se puedan revisar y discutir.

### 5. Presentación

La CLI, `--json` y el panel solo presentan. Ninguna regla lee texto traducido, y ninguna capa de
presentación decide nada.

## Las capacidades se descubren, no se suponen

Lo que una máquina puede medir depende de su driver, no solo de su SO. Algunos drivers de Linux no
dan datos de ocupación del canal y dejan sus contadores de reintentos a cero. airmedic los marca
como `unsupported`, no como un 0 % limpio. Un driver de Windows puede dar los reintentos a través
de `WLAN_PHY_FRAME_STATISTICS`. `airmedic capabilities` muestra el estado, la fuente y el método de
cada medición en la máquina actual.

## Formato del informe

`doctor --json` escribe el esquema 1 (`internal/report`). Las reglas:

- **Los campos desconocidos se ignoran**, y los tipos de medición desconocidos se cargan como
  `unavailable`. Los informes de versiones más nuevas se siguen pudiendo cargar.
- **Un `measured` o `estimated` sin valor se carga como `unavailable`.**
- **Cualquier otro número de esquema se rechaza** con `compare.err.schema`. Un cambio de formato
  sube el número.

## Mapa de paquetes

| Paquete | Papel |
|---------|-------|
| `cmd/airmedic` | Conecta las implementaciones reales con la CLI |
| `internal/cli` | Comandos de Cobra; presenta a partir de datos y se prueba con dobles |
| `internal/measure` | `M[T]`, tipos de medición, estadísticas de latencia |
| `internal/report` | Tipos del esquema 1 del informe |
| `internal/wifi`, `internal/parse` | Backends Wi-Fi por plataforma; parsers de salida de herramientas |
| `internal/netinfo`, `internal/dnsconf`, `internal/lan` | Rutas y contadores, leer y cambiar el DNS, dispositivos de la red local |
| `internal/probe`, `internal/speedtest` | Sondas ICMP, TCP y DNS, latencia bajo carga; prueba de velocidad de Cloudflare |
| `internal/diag` | `Collect`, `Diagnose`, `Compare`, `Capabilities` |
| `internal/monitor`, `internal/store`, `internal/alerts`, `internal/server` | Monitor en vivo, historial, alertas, servidor HTTP/SSE del panel |
| `internal/term`, `i18n` | Salida de terminal, QR, portapapeles; catálogos y elección de idioma |
| `internal/execx` | Ejecuta las herramientas de respaldo: nunca con shell y siempre con límite de tiempo |
| `webui` | El panel incrustado |

## Hoja de ruta

**Lo siguiente**
- **Backend de Windows sobre la Native Wifi API** (`wlanapi.dll` mediante `x/sys/windows`): RSSI
  real, estadísticas PHY con reintentos y escaneos sin leer `netsh`.
- **Backend de macOS sobre CoreWLAN** mediante cgo. Leer el SSID exige permiso de Localización, lo
  que en la práctica significa una app firmada; mientras tanto se mantienen los respaldos de texto.
- **Pruebas en Macs y PCs con Windows reales.** Hoy esas plataformas solo se prueban contra salidas
  capturadas.

**Trabajo futuro (sin empezar)**
- **Un corpus de informes anonimizados** de problemas reales, usado como tests de regresión para
  las reglas: cada informe con su causa conocida.
- **Inferencia probabilística.** Sustituir los umbrales fijos por P(H | E) ∝ P(E | H)·P(H) sobre las
  causas posibles H (interferencia, distancia, router saturado, proveedor, DNS…). Así cada hallazgo
  llevaría una probabilidad real en vez de una confianza aproximada.
- **Diagnóstico activo.** Elegir el siguiente experimento según la información que se espera ganar
  por unidad de coste (tiempo, datos consumidos), en lugar de lanzar siempre la misma secuencia.
