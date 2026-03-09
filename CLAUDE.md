# CLAUDE.md

Этот файл содержит инструкции для Claude Code (claude.ai/code) при работе с кодом в этом репозитории.

## Обзор проекта

Bridge MCP → Anthropic API на Go. Сервер предоставляет демо-инструменты (`get_weather`, `add_numbers`) через stdio. Клиент (bridge) подключается к MCP-серверу, конвертирует инструменты в формат Anthropic API и реализует agentic loop: Claude вызывает tool → bridge вызывает MCP-сервер → результат возвращается Claude.

## Архитектура

- `client/main.go` — **bridge-клиент** MCP → Anthropic API. Запускает MCP-сервер как subprocess, обнаруживает инструменты, конвертирует их в формат Anthropic API и запускает agentic loop с Claude (claude-haiku-4-5). Промпт берётся из аргументов командной строки или используется дефолтный.
- `server/main.go` — MCP-**сервер** (stdio). Регистрирует инструменты с типизированными структурами аргументов и обработчиками через `mcp.AddTool`.

## SDK

- MCP: `github.com/modelcontextprotocol/go-sdk v0.2.0`
- Anthropic: `github.com/anthropics/anthropic-sdk-go v1.26.0`

**Заметки по MCP SDK v0.2.0:**
- Транспорты создаются через конструкторы: `mcp.NewCommandTransport(cmd)`, `mcp.NewStdioTransport()`
- `client.Connect(ctx, transport)` — без третьего аргумента
- `ListTools` возвращает `[]*mcp.Tool` (указатели)
- `Content` — интерфейс; текстовый контент: `&mcp.TextContent{Text: "..."}`
- Тег `jsonschema` используется целиком как description (формат `description=...` запрещён)

**Заметки по Anthropic SDK (Go):**
- `anthropic.NewClient()` возвращает значение (не указатель)
- `ToolParam.Description` — `param.Opt[string]`, устанавливать через `anthropic.String(desc)`
- `ToolInputSchemaParam.Properties` — `any` (принимает `map[string]any`)
- `ContentBlockUnion` — flat struct с полями `Type`, `Text`, `ID`, `Name`, `Input` (`json.RawMessage`)
- `StopReasonToolUse` — сигнал для продолжения agentic loop
- Хелперы: `NewToolUseBlock(id, input, name)`, `NewToolResultBlock(toolUseID, text, isError)`
- Конвертация MCP → Anthropic требует JSON roundtrip (`jsonschema.Schema` → `map[string]any`)

## Команды

```bash
# Установить зависимости
go mod tidy

# Запустить bridge-клиент (требуется ANTHROPIC_API_KEY)
ANTHROPIC_API_KEY=sk-... go run ./client
ANTHROPIC_API_KEY=sk-... go run ./client "Сложи 100 и 200"

# Запустить сервер отдельно (stdio, ожидает MCP JSON-RPC на stdin)
go run ./server
```

## Требования

- Go 1.23+
- `ANTHROPIC_API_KEY` — ключ Anthropic API для bridge-клиента
