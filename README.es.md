# airmedic

[English](README.md) · **Español**

[![ci](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/ZeroCode0c/airmedic.svg)](https://pkg.go.dev/github.com/ZeroCode0c/airmedic)
![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8)
![Linux | macOS | Windows](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**Un médico del Wi-Fi para desarrolladores: mide el enlace, el router, la conexión y el DNS, te dice dónde está el problema y con cuánta seguridad, y lo muestra en la terminal o en un panel local.**

airmedic nació como fork de [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi), con agradecimiento a su autor por la herramienta original. La versión 2 es una reescritura en Go (ver [CHANGELOG.md](CHANGELOG.md) y [docs/ARCHITECTURE.es.md](docs/ARCHITECTURE.es.md)).

- **Un único binario estático.** Sin Node.js ni runtime; el panel en Svelte va dentro.
- **Datos de la fuente, no de raspar texto.** En Linux habla con NetworkManager por D-Bus y con el kernel por nl80211, lee `/proc` y lanza sus propias sondas ICMP, TCP y DNS. Las herramientas de texto (`nmcli`, `iw`, `ping`, `netsh`…) solo son respaldo.
- **Cada número dice de dónde sale.** Cada valor está *medido*, *estimado* (y cómo), o falta con un motivo: *no soportado* por el driver, *permiso denegado*, *tiempo agotado*, *fallido* u *omitido*. Un valor que falta nunca se muestra como número.
- **Un diagnóstico, no una lista de números.** `doctor` distingue un router que ignora el ping de uno caído, la latencia del Wi-Fi de la del proveedor, la interferencia de la distancia, y un DNS lento de un internet lento. Cada hallazgo tiene gravedad, nivel de confianza y la evidencia que lo sostiene.
- **Reproducible.** `doctor --json` guarda un informe. `analyze` vuelve a diagnosticarlo y `compare` muestra qué cambió entre dos informes.
- **Seguro por defecto.** El panel escucha solo en `127.0.0.1` y pide un token por ejecución; `doctor` nunca lee tu contraseña Wi-Fi.

> Las capturas están pendientes; los ejemplos de abajo son salida de texto con datos de demostración.

## Instalación

### Nix / NixOS

```bash
nix run github:ZeroCode0c/airmedic -- doctor
```

Como input de un flake (NixOS o Home Manager):

```nix
inputs.airmedic = {
  url = "github:ZeroCode0c/airmedic";
  inputs.nixpkgs.follows = "nixpkgs";
};
# …
home.packages = [ inputs.airmedic.packages.${pkgs.stdenv.hostPlatform.system}.default ];
```

El paquete incluye el panel. `ping` e `iw` van incluidos como respaldo; NetworkManager lo pone tu sistema.

### Desde el código

Necesitas Go 1.26+, y Node.js 20+ para el panel.

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make build                 # compila el panel, lo incrusta y genera bin/airmedic
make install               # lo copia a ~/.local/bin (PREFIX=… para cambiarlo)
```

`go install github.com/ZeroCode0c/airmedic/cmd/airmedic@latest` también funciona, pero `go install` no puede compilar el panel en Svelte. La CLI queda completa; `monitor` muestra entonces una página de «panel no compilado».

### Docker

```bash
docker compose up -d --build
docker compose logs airmedic-monitor   # muestra el enlace del panel con su token
```

El contenedor solo ejecuta el monitor, con `network_mode: host` para ver el tráfico del host. Sus datos se guardan en el volumen `airmedic-data`. Los datos Wi-Fi (señal, contraseñas, redes) no están disponibles dentro del contenedor; el ancho de banda, la latencia, el historial y las alertas sí.

### Plataformas

| SO | Estado | Fuentes de datos |
|----|--------|------------------|
| **Linux** | Probado en hardware real | NetworkManager (D-Bus) para identidad, escaneo, secretos y DNS. nl80211 para señal real en dBm, velocidad del enlace, reintentos y ocupación del canal. `/proc/net/{wireless,route,dev,arp}`. Sockets ICMP sin privilegios. Respaldo: `nmcli`, `iw`, `ping`, `ip`. |
| **macOS** | Compila y pasa los tests con capturas; **no probado en un Mac real** | `airport` si existe; si no, `system_profiler`, `networksetup`, `ipconfig`, `security`. macOS 14.4 quitó `airport`, y el SSID puede salir oculto si la terminal no tiene permiso de Localización. |
| **Windows** | Compila y pasa los tests con capturas; **no probado en un PC real** | `netsh` (entiende la salida traducida); la señal es *estimada* a partir del porcentaje que da Windows. Leer contraseñas y cambiar el DNS requiere una terminal de administrador. |

Ejecuta `airmedic capabilities` para ver qué puede medir tu máquina. Depende del driver, no solo del SO: algunos drivers Wi-Fi no dan datos de ocupación del canal ni contadores de reintentos.

## Uso

| Comando | Qué hace |
|---------|----------|
| `airmedic doctor` | Diagnóstico completo: conexión, radio, router, internet, velocidad, DNS y hallazgos |
| `airmedic doctor --deep` | Además mide la latencia bajo carga (bufferbloat), compara resolutores DNS y lee los contadores de radio |
| `airmedic doctor --no-speed` | Sin prueba de velocidad |
| `airmedic doctor --json > informe.json` | Guarda el informe en JSON (siempre en inglés) |
| `airmedic doctor --compare antes.json` | Diagnostica ahora y compara con un informe anterior |
| `airmedic compare <antes.json> <después.json> [--json]` | Compara dos informes guardados sin medir nada |
| `airmedic analyze <informe.json> [--json]` | Vuelve a diagnosticar un informe guardado, incluso de otra máquina |
| `airmedic explain [código]` | Qué significa un hallazgo y qué hacer; sin código, los lista todos |
| `airmedic capabilities [--json]` | Qué puede medir esta máquina y cómo |
| `airmedic signal` | Intensidad de la señal en dBm con barra de calidad |
| `airmedic speed` | Prueba de bajada y subida contra Cloudflare |
| `airmedic watch [-i 2]` | Estadísticas en vivo en la terminal |
| `airmedic monitor [-p 3142] [-i 5] [--host 127.0.0.1] [--ping-host 1.1.1.1] [--no-open]` | Panel web local con historial y alertas (`ui` es un alias) |
| `airmedic pass [red] [-c]` | Contraseña de la red actual o de una guardada; `-c` la copia |
| `airmedic qr [red]` | Código QR que el móvil escanea para conectarse |
| `airmedic list` | Perfiles Wi-Fi guardados |
| `airmedic dns [show]` | Servidores DNS en uso |
| `airmedic dns set <primario> [secundario]` | Usa estos servidores DNS en la conexión activa |
| `airmedic dns fix` | Cambia a Cloudflare (`1.1.1.1` / `1.0.0.1`) |
| `airmedic dns reset` | Vuelve a los servidores del DHCP |
| `airmedic lang [código] [--reset]` | Muestra, cambia u olvida el idioma de la interfaz |

`--no-lang-prompt` vale en cualquier parte de la línea de comandos y se salta la pregunta de idioma del primer arranque.

### Ejemplo

```
$ airmedic doctor --deep --no-speed

  airmedic doctor — diagnóstico completo de la red
  ────────────────────────────────────────────────

  Conexión
  Red                  OficinaCasa
  Seguridad            WPA2

  Señal
  Intensidad           -58 dBm (Buena)
  Ruido                no soportado (the driver reports no noise floor)
  Canal                36 (5 GHz)
  Saturación           Baja — 1 red más en este canal · puntuación 0.6

  Red
  Router (ping)        3.9 ms · jitter 0.4 ms · pérdida 0 %
  Router (TCP)         4.6 ms · jitter 1.1 ms · pérdida 0 %
  Internet (ping)      19.8 ms · jitter 1.7 ms · pérdida 0 %
  Internet (TCP)       21.2 ms · jitter 2.9 ms · pérdida 0 %

  Resolutores DNS
  Sistema              92.4 ms · 0 sin respuesta
  Cloudflare 1.1.1.1   18.3 ms · 0 sin respuesta

  Conclusiones
  ⚠ Avisos
    DNS lento (92.4 ms)
      El resolutor del sistema tarda 92.4 ms mientras que 1.1.1.1 responde en 18.3 ms.
      → Cámbialo con airmedic dns set 1.1.1.1.
      confianza: alta · evidencia: best=1.1.1.1, bestMs=18.3, systemMs=92.4
```

Los motivos técnicos de los datos que faltan (como «the driver reports no noise floor») aún salen en inglés.

### Qué diagnostica `doctor`

`airmedic explain` lista todos los códigos de hallazgo. Se agrupan en estas familias:

| Familia | Hallazgos | Cómo |
|---------|-----------|------|
| Alcance | sin puerta de enlace; router mudo, inalcanzable o que solo filtra el ping; internet inalcanzable, que filtra el ping o que bloquea TCP (cortafuegos, proxy, portal cautivo) | ICMP y TCP se miden por separado. «Inalcanzable» exige que fallen los dos; si solo falla uno, airmedic dice cuál y baja la confianza. |
| De dónde vienen la latencia y la pérdida | enlace Wi-Fi lento, pérdida local, latencia o pérdida añadidas más allá del router, latencia alta | Compara el salto hasta el router con el salto hasta internet. |
| Radio | señal débil, SNR bajo, canal ocupado, reintentos por distancia o por interferencia, canal saturado, banda de 2,4 GHz | Usa dBm reales de nl80211 cuando los hay. Los vecinos se ponderan por su señal y por cuánto se solapa su canal, no solo se cuentan. La ocupación del canal y los reintentos salen de los contadores del driver, cuando los tiene. |
| Carga | bufferbloat en bajada o en subida, bajada lenta, prueba de velocidad fallida | `--deep` mide la latencia mientras satura el enlace y la compara con la latencia en reposo. Se usa la misma sonda en los dos casos. |
| DNS | sin DNS; resolutor que falla, poco fiable o lento | `--deep` cronometra el resolutor del sistema contra 1.1.1.1, 8.8.8.8 y 9.9.9.9. Si tu resolutor es un reenviador local (Tailscale MagicDNS, el router, un Pi-hole), el consejo es cambiar su servidor de salida, no sustituirlo. Sustituirlo rompería tus nombres privados. |

Cada hallazgo lleva un `code` estable, una gravedad (`critical`, `warn`, `info`), una confianza (`high`, `medium`, `low`) y los números que llevaron a él.

### Panel web

```
$ airmedic monitor

  airmedic monitor — monitorización continua de la red

  Panel        http://127.0.0.1:3142/auth?token=…
  Intervalo    cada 5s
  Datos        ~/.airmedic/history.json
```

El navegador abre el enlace `/auth?token=…`, que deja una cookie para esta ejecución. Páginas:

- **Panel**: gráficas de ancho de banda y latencia en vivo.
- **Historial**: 1 h, 6 h, 24 h o 7 d, exportable a CSV o JSON.
- **Redes**: redes guardadas, ver contraseñas, códigos QR.
- **DNS**: cambiar los servidores DNS.
- **Dispositivos**: equipos vistos en tu red local.
- **Alertas**: reglas con notificaciones de escritorio y webhooks, que llegan en vivo.

`--host 0.0.0.0` hace el panel accesible desde tu red. Cualquiera con el enlace del token podría entonces leer tus contraseñas Wi-Fi guardadas y cambiar tu DNS, así que lee antes [SECURITY.md](SECURITY.md).

### API REST

Todas las rutas piden la cookie de sesión o `Authorization: Bearer <token>`.

```
GET  /api/status           Estado actual
GET  /api/networks         Redes Wi-Fi guardadas
GET  /api/password/{name}  Contraseña de una red
GET  /api/dns              Servidores DNS actuales
POST /api/dns              Cambiar DNS { primary, secondary } o { reset: true }
GET  /api/devices          Dispositivos de la red local
GET  /api/alerts           Configuración de alertas
POST /api/alerts           Añadir, activar o borrar reglas
GET  /api/alerts/log       Alertas recientes
GET  /api/history?range=   Historial (1h, 6h, 24h, 7d)
SSE  /events               Eventos en vivo (history, tick, info, alert)
```

## Variables de entorno

| Variable | Significado | Por defecto |
|----------|-------------|-------------|
| `AIRMEDIC_LANG` | Idioma de la interfaz para una ejecución (`en`, `es`) | el elegido; si no, el del sistema |
| `AIRMEDIC_HOME` | Dónde se guardan el historial y las alertas | `~/.airmedic` |
| `AIRMEDIC_TOKEN` | Token fijo para el panel en lugar de uno aleatorio | aleatorio en cada ejecución |
| `XDG_CONFIG_HOME` | El idioma elegido se guarda en `$XDG_CONFIG_HOME/airmedic/config.json` | `~/.config` |
| `NO_COLOR` / `FORCE_COLOR` | Desactiva / fuerza los colores | colores solo en una terminal |
| `AIRMEDIC_HW_TEST` | `1` ejecuta los tests que necesitan hardware Wi-Fi real | desactivado |

## Seguridad

El panel puede leer todas las contraseñas Wi-Fi guardadas y cambiar tu DNS. Por eso escucha en `127.0.0.1`, pide un token aleatorio en cada ejecución, comprueba las cabeceras `Host` y `Origin` y envía una CSP estricta. Las herramientas externas se ejecutan siempre sin shell. La prueba de velocidad habla con `speed.cloudflare.com` y las sondas llegan a `1.1.1.1` y a los resolutores públicos. Nada más sale de tu máquina salvo que configures un webhook. Detalles y cómo avisar de una vulnerabilidad: [SECURITY.md](SECURITY.md).

## Idiomas

La CLI y el panel están en **inglés** y **español**. El idioma se elige en este orden:

1. `AIRMEDIC_LANG`.
2. El idioma guardado (`airmedic lang es`).
3. El del sistema (`LC_ALL`, `LC_MESSAGES`, `LANG`).
4. Inglés.

La primera vez que se usa en una terminal, airmedic pregunta cuál quieres. La salida para máquinas (`--json`, la API) se queda en inglés.

### Añadir un idioma

1. Copia `i18n/en.json` (CLI) y `web/src/lib/i18n/en.json` (panel) a `<código>.json`, por ejemplo `fr.json`.
2. Traduce los valores, mantén las claves y las `{variables}` y pon en `_meta.name` el nombre del idioma en ese idioma.
3. Ejecuta `make test`. Comprueba que todos los catálogos tienen las mismas claves, variables y formas de plural, y que existe cada clave que usa el código.
4. Si quieres, añade un `README.<código>.md`.

## Desarrollo

```bash
make build      # panel + binario en bin/airmedic
make test       # go test ./...
make check      # gofmt, vet para Linux/macOS/Windows, tests con -race, comprobación del panel y build (lo que corre el CI)
make cross      # binarios para linux, darwin y windows en dist/
```

Cómo está construido y por qué: [docs/ARCHITECTURE.es.md](docs/ARCHITECTURE.es.md). Cómo contribuir: [CONTRIBUTING.md](CONTRIBUTING.md).

## Licencia

[MIT](LICENSE). Obra original © Tomy Maritano; fork y reescritura © ZeroCode0c.
