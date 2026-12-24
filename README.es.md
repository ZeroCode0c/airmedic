# airmedic

[English](README.md) · **Español**

[![ci](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml/badge.svg)](https://github.com/ZeroCode0c/airmedic/actions/workflows/ci.yml)
![Node 20+](https://img.shields.io/badge/node-20%2B-blue)
![Linux | macOS | Windows](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

**Una CLI para desarrolladores que diagnostica, inspecciona, monitoriza y comparte tu Wi-Fi: señal, contraseñas, códigos QR, DNS, velocidad y un panel en vivo, con las herramientas que tu sistema ya tiene.**

Esto es un fork de [tomymaritano/devwifi](https://github.com/tomymaritano/devwifi), con agradecimiento a su autor por la herramienta original. El fork corrige varios problemas de seguridad y bugs (ver [CHANGELOG.md](CHANGELOG.md)), añade inglés y español, y añade tests y CI.

- **Sin herramientas extra.** Lee lo que ya saben `nmcli`, `netsh`, `networksetup` y `security`.
- **Números reales.** Señal en dBm, latencia, velocidad de bajada y subida, congestión del canal según las redes que te rodean.
- **Comparte el Wi-Fi con un QR** en la terminal o en el panel, generado en local.
- **Monitorización en vivo** en la terminal (`watch`) o en un panel web (`monitor`) con historial, alertas y exportación.
- **Seguro por defecto.** El panel escucha solo en `127.0.0.1` y pide un token distinto en cada ejecución.

> Las capturas están pendientes; los ejemplos de abajo son salida de texto con datos de demostración.

## Instalación

Este fork no está publicado en npm. Instálalo desde el código (Node.js 20 o superior):

```bash
git clone https://github.com/ZeroCode0c/airmedic
cd airmedic
make install    # npm ci en la raíz y en web/
make build      # compila el panel y la CLI
npm link        # pone `airmedic` en tu PATH
```

### Requisitos por sistema

| Sistema | Necesita | Notas |
|---------|----------|-------|
| **Linux** | NetworkManager (`nmcli`); `iw` opcional | Leer contraseñas puede pedir polkit/root. |
| **macOS** | `networksetup`, `security`, `system_profiler` (incluidos) | Apple quitó la herramienta `airport` en macOS 14.4; airmedic recurre a `system_profiler`. El SSID puede aparecer oculto si la terminal no tiene permiso de Localización. **Este fork no ha probado macOS en hardware real.** |
| **Windows** | `netsh` (incluido) | Leer contraseñas y cambiar el DNS requieren una terminal de administrador. |

## Uso

| Comando | Qué hace |
|---------|----------|
| `airmedic pass [red] [-c, --copy]` | Muestra la contraseña de la red actual o de una guardada; `--copy` la copia al portapapeles |
| `airmedic qr [red]` | Código QR que los móviles escanean para conectarse |
| `airmedic list` | Perfiles Wi-Fi guardados (solo Wi-Fi, ni Ethernet ni VPN) |
| `airmedic signal` | Intensidad de la señal en dBm con una barra de calidad |
| `airmedic speed` | Test de velocidad de bajada/subida contra Cloudflare |
| `airmedic dns` | Servidores DNS actuales |
| `airmedic dns set <primario> [secundario]` | Usa los servidores DNS indicados |
| `airmedic dns fix` | Cambia a Cloudflare (`1.1.1.1` / `1.0.0.1`) |
| `airmedic dns reset` | Vuelve al DNS automático (de DHCP) |
| `airmedic doctor [--no-speed] [--json]` | Diagnóstico completo: conexión, señal, latencia, velocidad, DNS y avisos |
| `airmedic monitor [-p 3142] [-i 5] [--host 127.0.0.1] [--no-open]` | Panel web con monitorización continua |
| `airmedic ui` | Alias de `monitor`, con las mismas opciones |
| `airmedic watch [-i 2]` | Estadísticas en vivo en la terminal con minigráficas |
| `airmedic lang [código \| --reset]` | Muestra, cambia u olvida el idioma de la interfaz |

`--no-lang-prompt` funciona con cualquier comando y se salta la pregunta de idioma del primer arranque.

### Ejemplos

```
$ airmedic pass "CoffeeShop_5G" --copy

  Red          CoffeeShop_5G
  Contraseña   guest1234

  Copiada al portapapeles ✓
```

```
$ airmedic doctor --no-speed

  airmedic doctor — diagnóstico completo de red
  ────────────────────────────────────────────────

  Conexión
  Red            HomeOffice
  Contraseña     Ho********ce
  Seguridad      WPA2

  Señal
  Intensidad     -52 dBm (Buena)
  Canal          36 (5 GHz)
  Congestión     Baja — 2 redes en canales cercanos

  Red
  IP local       192.168.1.42
  Puerta enlace  192.168.1.1
  Latencia       8 ms

  DNS
  Servidor       1.1.1.1 (Cloudflare)

  ✓ No se detectaron problemas
```

`doctor --json` imprime los mismos datos en JSON (siempre en inglés) para scripts.

### Panel web

```
$ airmedic monitor

  airmedic monitor — monitorización continua de red

  Panel        http://127.0.0.1:3142/auth?token=…
  Intervalo    cada 5 s
  Datos        ~/.airmedic/history.json
```

El navegador abre el enlace `/auth?token=…`, que guarda una cookie para esta ejecución. Sin ella, la API y el flujo en vivo responden `401`, también `/api/status`. Páginas:

- **Panel**: gráficas de ancho de banda y latencia en vivo.
- **Historial**: 1 h / 6 h / 24 h / 7 d, exportable a CSV o JSON.
- **Redes**: redes guardadas, mostrar contraseñas, códigos QR.
- **DNS**: cambia entre Cloudflare, Google, Quad9, OpenDNS o servidores propios.
- **Dispositivos**: dispositivos de la tabla ARP de tu red.
- **Alertas**: reglas con notificaciones de escritorio y webhooks.

`--host 0.0.0.0` hace que el panel sea accesible desde otros dispositivos de tu red. Entonces cualquiera con el enlace del token puede leer tus contraseñas Wi-Fi guardadas y cambiar tu DNS; lee antes [SECURITY.md](SECURITY.md).

### API REST

Todos los endpoints necesitan la cookie de sesión.

```
GET  /api/status           Estadísticas actuales
GET  /api/networks         Redes Wi-Fi guardadas
GET  /api/password/:name   Contraseña de una red
GET  /api/dns              Servidores DNS actuales
POST /api/dns              Cambia el DNS { primary, secondary }
GET  /api/devices          Dispositivos de la red local
GET  /api/alerts           Configuración de alertas
POST /api/alerts           Añade, activa/desactiva o borra reglas
GET  /api/alerts/log       Alertas recientes
GET  /api/history?range=   Historial (1h, 6h, 24h, 7d)
SSE  /events               Flujo de eventos en vivo
```

### Docker

El contenedor solo ejecuta el monitor. Las herramientas Wi-Fi como `nmcli` no están dentro, así que `signal`, `pass`, `qr` y la página Redes no funcionan ahí; el ancho de banda, la latencia, el historial y las alertas sí.

```bash
docker compose up -d --build
docker compose logs airmedic-monitor   # muestra el enlace del panel con su token
```

Usa `network_mode: host` para ver el tráfico del equipo, escucha en `127.0.0.1:3142` del equipo y guarda sus datos en el volumen `airmedic-data`.

## Variables de entorno

| Variable | Significado | Por defecto |
|----------|-------------|-------------|
| `AIRMEDIC_LANG` | Idioma de la interfaz para una ejecución (`en`, `es`) | el guardado y, si no, el del sistema |
| `AIRMEDIC_HOME` | Dónde se guardan el historial y las alertas | `~/.airmedic` |
| `XDG_CONFIG_HOME` | El idioma elegido se guarda en `$XDG_CONFIG_HOME/airmedic/config.json` | `~/.config` |

## Seguridad

El panel puede leer todas las contraseñas Wi-Fi guardadas y cambiar tu DNS, por eso escucha en `127.0.0.1` y pide un token aleatorio en cada ejecución. El test de velocidad habla con `speed.cloudflare.com`; nada más sale de tu equipo salvo que configures un webhook. Detalles y cómo reportar una vulnerabilidad: [SECURITY.md](SECURITY.md).

## Idiomas

La CLI y el panel están en **inglés** y **español**. El idioma se elige en este orden: `AIRMEDIC_LANG`, el guardado (`airmedic lang es`), el del sistema (`LC_ALL`, `LC_MESSAGES`, `LANG`) y, si no, inglés. En el primer arranque en una terminal, airmedic te pregunta cuál quieres.

La salida para máquinas (`--json`, la API) se queda en inglés.

### Añadir un idioma

1. Copia `i18n/en.json` (CLI) y `web/src/lib/i18n/en.json` (panel) a `<código>.json`, por ejemplo `fr.json`.
2. Traduce los valores, conserva las claves y las `{variables}`, y pon en `_meta.name` el nombre del idioma en su idioma.
3. Ejecuta `make test`: comprueba que todos los catálogos tienen las mismas claves y variables.
4. Opcional: añade un `README.<código>.md`.

## Desarrollo

```bash
make install   # dependencias
make test      # tests unitarios (vitest)
make check     # typecheck + tests + check del panel + build (lo que corre el CI)
npm run dev -- doctor     # ejecuta la CLI desde el código
npm run dev:web           # servidor de desarrollo del panel (proxy a un monitor en marcha)
```

Ver [CONTRIBUTING.md](CONTRIBUTING.md).

## Licencia

[MIT](LICENSE). Obra original © Tomy Maritano; cambios del fork © ZeroCode0c.
