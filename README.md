# mainframe-data-mcp

[![ci](https://github.com/facundogirardi/mainframe-data-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/facundogirardi/mainframe-data-mcp/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![MCP](https://img.shields.io/badge/MCP-Streamable_HTTP-6B4FBB)](https://modelcontextprotocol.io)
[![Cloud Run](https://img.shields.io/badge/Cloud_Run-desplegado-4285F4?logo=googlecloud&logoColor=white)](https://mainframe-data-mcp-copognmqpa-uc.a.run.app)

Servidor **Model Context Protocol** en Go que les da a los agentes de IA (Claude, Copilot, Cursor…) herramientas **exactas** para leer y migrar datos de mainframe: EBCDIC, COMP-3, copybooks COBOL/Natural y JCL.

> Un LLM puede explicar un copybook, pero calcular a mano que `CLI-SALDO` va de la posición 41 a la 47 o decodificar `0000000152075D` es donde se equivoca. Este servidor hace las cuentas; el agente razona sobre resultados verificables.

**Demo en vivo con playground:** https://mainframe-data-mcp-copognmqpa-uc.a.run.app

## Objetivo

- Darles a los agentes de IA **herramientas exactas** para trabajar con datos de mainframe (EBCDIC, COMP-3, copybooks y JCL), para que no calculen posiciones ni decodifiquen importes "de memoria".
- Poder usarlo remoto (HTTP en Cloud Run) o local por stdio, sin que los datos salgan de la máquina.

## Herramientas

| Herramienta | Qué hace |
|---|---|
| `copybook_layout` | Diseño de registro de un copybook COBOL o data area Natural: nivel, tipo, desde/hasta, longitud, OCCURS, REDEFINES y totales. |
| `decode_record` | Decodifica un registro (hex o base64) campo por campo: EBCDIC/ASCII, COMP-3, zoned con signo, binarios. Importes como **decimal exacto**, nunca `float64`. |
| `copybook_to_go` | Genera structs Go (gofmt) con etiquetas `json` y `mf:"desde,longitud,tipo"` para el servicio migrado. |
| `analyze_jcl` | Pasos, programas y utilidades, linaje de datasets (quién crea, lee y borra), lint y diagrama **Mermaid** del flujo. |
| `packed_decimal` | Codifica/decodifica COMP-3 validando nibbles y signo. |
| `ebcdic_convert` | Texto ↔ EBCDIC en cp037, cp1047 y cp1140. |

Además expone **recursos** (copybook, registro EBCDIC y job de ejemplo) y **prompts** (`migrar_copybook_a_go`, `documentar_job_jcl`) que guían al agente por un flujo de migración completo.

## Uso

Remoto (Claude Code):

```bash
claude mcp add --transport http mainframe https://mainframe-data-mcp-copognmqpa-uc.a.run.app/mcp
```

Local por stdio (Claude Desktop o cualquier cliente MCP), sin enviar datos a ningún servidor:

```bash
go install github.com/facundogirardi/mainframe-data-mcp/cmd/mainframe-data-mcp@latest
```

```json
{ "mcpServers": { "mainframe": { "command": "mainframe-data-mcp", "args": ["-stdio"] } } }
```

Ejemplo de pedido al agente: *"Decodificá este registro del maestro de clientes con el copybook CLIENTE y decime si el saldo y la fecha tienen sentido"*.

## Arquitectura

```mermaid
flowchart LR
  A[Agente IA] -- JSON-RPC / Streamable HTTP --> H["/mcp (stateless)"]
  A2[Claude Desktop] -- stdio --> S
  H --> S[mcp.Server]
  S --> R[record] --> RL[(recordlayout\nparser COBOL/Natural)]
  S --> N[numeric\nCOMP-3 · zoned · binario]
  S --> E[ebcdic\ncp037 · cp1047 · cp1140]
  S --> G[gogen\nstructs Go]
  S --> J[jcl\nparser · linaje · lint · Mermaid]
```

- **Paquetes reutilizables** (`ebcdic`, `numeric`, `record`, `gogen`, `jcl`) independientes del protocolo: se pueden importar desde cualquier programa Go.
- Reutiliza el parser de copybooks de [recordlayout](https://github.com/facundogirardi/recordlayout).
- SDK oficial [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk) en modo **stateless**: cada pedido es independiente, así Cloud Run escala horizontalmente y a cero.
- Herramientas anotadas como `readOnly`; límite de tamaño por argumento, de cuerpo HTTP y rate limit por IP para la instancia pública.

## Desarrollo

```bash
go test ./...                       # unitarios + cliente MCP en memoria + HTTP end-to-end
go run ./cmd/mainframe-data-mcp     # http://localhost:8080
```

## Despliegue (costo cero)

Cloud Run en `us-central1` con `min-instances=0` y `max-instances=2`: sin tráfico no hay instancias, y el uso de una demo queda dentro de la capa gratuita. La imagen es `distroless` (~10 MB) y Artifact Registry conserva solo las últimas versiones.

GitHub Actions despliega en cada push a `main` con **Workload Identity Federation** (sin claves de cuentas de servicio). La cuenta de runtime no tiene ningún rol. Configuración inicial: [`deploy/setup-gcp.sh`](deploy/setup-gcp.sh).

## Flujo de trabajo con Git

- `main` es la rama estable: siempre compila y pasa los tests.
- Cada cambio se hace en una rama corta que sale de `main`, con un prefijo según el tipo: `feat/`, `fix/`, `docs/` o `chore/`.
- Los commits son chicos y describen qué cambia y por qué (por ejemplo, `fix: redondeo de importes negativos`).
- Se abre un Pull Request contra `main`. GitHub Actions corre `gofmt`, `go vet`, los tests con `-race` y cobertura, el build de la imagen y una prueba de humo del contenedor. Se mergea solo con el CI en verde.

```bash
git switch main && git pull
git switch -c feat/mi-cambio
# cambios + tests; antes de subir, lo mismo que corre el CI:
gofmt -l .          # no tiene que listar nada
go vet ./...
go test -race ./...
git add -A && git commit -m "feat: descripción del cambio"
git push -u origin feat/mi-cambio
gh pr create --fill
```

Cuando el CI de `main` termina en verde, el workflow `deploy` construye la imagen y la publica en **Cloud Run** (servicio `mainframe-data-mcp`) sin pasos manuales. También se puede lanzar a mano desde *Actions → deploy → Run workflow*. Para volver atrás, se revierte el commit (`git revert`) y el pipeline despliega la versión anterior.

## Licencia

MIT
