// client/main.go — bridge-клиент MCP → Anthropic API.
//
// 1. Подключается к MCP-серверу (stdio, subprocess)
// 2. Обнаруживает инструменты и конвертирует их в формат Anthropic API
// 3. Отправляет пользовательский промпт к Claude с инструментами
// 4. Реализует agentic loop: Claude вызывает tool → bridge вызывает MCP → результат возвращается Claude

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// main — точка входа bridge-клиента.
//
// Оркестрирует весь pipeline:
//  1. Читает ANTHROPIC_API_KEY из окружения
//  2. Берёт промпт из аргументов CLI или использует дефолтный
//  3. Подключается к MCP-серверу (subprocess) и получает список инструментов
//  4. Конвертирует MCP-инструменты в формат Anthropic API
//  5. Запускает agentic loop: Claude ↔ MCP-сервер
//  6. Печатает финальный ответ Claude
func main() {
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		log.Fatal("ANTHROPIC_API_KEY не задан")
	}

	// Промпт из CLI-аргументов или дефолтный (демонстрирует оба инструмента)
	prompt := "Какая погода в Москве? А сколько будет 18 + 25?"
	if len(os.Args) > 1 {
		prompt = strings.Join(os.Args[1:], " ")
	}

	ctx := context.Background()

	// 1. Подключаемся к MCP-серверу (запускает ./server как дочерний процесс)
	session := connectMCP(ctx)
	defer session.Close()

	// 2. Обнаруживаем инструменты через MCP protocol (tools/list)
	toolsResult, err := session.ListTools(ctx, nil)
	if err != nil {
		log.Fatalf("ListTools: %v", err)
	}
	fmt.Printf("MCP: обнаружено %d инструментов\n", len(toolsResult.Tools))
	for _, t := range toolsResult.Tools {
		fmt.Printf("  - %s: %s\n", t.Name, t.Description)
	}

	// 3. Конвертируем MCP-схемы в формат Anthropic API
	tools := convertTools(toolsResult.Tools)

	// 4. Создаём Anthropic-клиент с API-ключом
	client := anthropic.NewClient(option.WithAPIKey(apiKey))

	// 5. Запускаем agentic loop: промпт → Claude → tool calls → MCP → Claude → ...
	fmt.Printf("\nПромпт: %s\n\n", prompt)
	result := runAgentLoop(ctx, client, session, tools, prompt)
	fmt.Printf("\n=== Финальный ответ ===\n%s\n", result)
}

// connectMCP создаёт MCP-клиент и подключается к серверу через stdio.
//
// CommandTransport запускает `go run ./server` как дочерний процесс и связывает
// его stdin/stdout с MCP JSON-RPC каналом. Connect выполняет MCP handshake
// (initialize) и возвращает готовую сессию для вызова инструментов.
func connectMCP(ctx context.Context) *mcp.ClientSession {
	client := mcp.NewClient(
		&mcp.Implementation{Name: "demo-client", Version: "1.0.0"},
		nil,
	)
	transport := mcp.NewCommandTransport(exec.Command("go", "run", "./server"))
	session, err := client.Connect(ctx, transport)
	if err != nil {
		log.Fatalf("MCP connect: %v", err)
	}
	return session
}

// convertTools конвертирует MCP-инструменты в формат Anthropic API.
//
// MCP SDK хранит схему параметров как jsonschema.Schema (Go-типы: map[string]*Schema),
// а Anthropic SDK ожидает ToolInputSchemaParam с полем Properties типа `any`.
// Прямое приведение типов невозможно, поэтому используется JSON roundtrip:
//
//	jsonschema.Schema → json.Marshal → []byte → json.Unmarshal → map[string]any
//
// Из полученной map извлекаются properties и required, которые передаются
// в ToolInputSchemaParam. Поле Type (= "object") задаётся автоматически zero value.
func convertTools(mcpTools []*mcp.Tool) []anthropic.ToolUnionParam {
	result := make([]anthropic.ToolUnionParam, 0, len(mcpTools))
	for _, t := range mcpTools {
		// JSON roundtrip: mcp jsonschema.Schema → map[string]any
		schemaBytes, err := json.Marshal(t.InputSchema)
		if err != nil {
			log.Fatalf("marshal schema for %s: %v", t.Name, err)
		}
		var schema map[string]any
		if err := json.Unmarshal(schemaBytes, &schema); err != nil {
			log.Fatalf("unmarshal schema for %s: %v", t.Name, err)
		}

		// Извлекаем properties (описание каждого параметра) и required (обязательные поля)
		properties, _ := schema["properties"]
		var required []string
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				if s, ok := r.(string); ok {
					required = append(required, s)
				}
			}
		}

		// Собираем ToolParam в формате Anthropic API.
		// Description оборачивается в anthropic.String() (тип param.Opt[string]).
		// ToolUnionParam — union-обёртка, OfTool указывает что это обычный tool (не computer_use и т.п.).
		toolParam := anthropic.ToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: properties,
				Required:   required,
			},
		}
		result = append(result, anthropic.ToolUnionParam{OfTool: &toolParam})
	}
	return result
}

// runAgentLoop реализует agentic loop между Claude и MCP-сервером.
//
// Алгоритм (до 10 итераций):
//  1. Отправляет messages + tools в Anthropic Messages API (claude-haiku-4-5)
//  2. Разбирает ответ: ContentBlockUnion с Type "text" или "tool_use"
//  3. Для каждого tool_use: десериализует Input (json.RawMessage) в map[string]any,
//     вызывает handleToolCall через MCP, получает текстовый результат
//  4. Если StopReason != "tool_use" — Claude закончил, возвращаем текст
//  5. Иначе: добавляем assistant message (text + tool_use блоки)
//     и user message (tool_result блоки), переходим к шагу 1
//
// Формат сообщений Anthropic API требует чередования ролей:
// assistant (содержит tool_use) → user (содержит tool_result).
func runAgentLoop(
	ctx context.Context,
	client anthropic.Client,
	session *mcp.ClientSession,
	tools []anthropic.ToolUnionParam,
	prompt string,
) string {
	messages := []anthropic.MessageParam{
		anthropic.NewUserMessage(
			anthropic.NewTextBlock(prompt),
		),
	}

	for i := 0; i < 10; i++ {
		// Отправляем текущую историю сообщений + доступные инструменты в Claude
		resp, err := client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     anthropic.ModelClaudeHaiku4_5,
			MaxTokens: 1024,
			Messages:  messages,
			Tools:     tools,
		})
		if err != nil {
			log.Fatalf("Messages.New: %v", err)
		}

		// assistantBlocks — блоки для assistant message (text + tool_use)
		// toolResults — блоки для user message (tool_result)
		var assistantBlocks []anthropic.ContentBlockParamUnion
		var toolResults []anthropic.ContentBlockParamUnion

		for _, block := range resp.Content {
			switch block.Type {
			case "text":
				// Текстовый ответ Claude — печатаем и сохраняем
				fmt.Printf("Claude: %s\n", block.Text)
				assistantBlocks = append(assistantBlocks,
					anthropic.NewTextBlock(block.Text))

			case "tool_use":
				// Claude хочет вызвать инструмент — Input содержит JSON-аргументы
				fmt.Printf("Claude -> tool: %s(%s)\n", block.Name, string(block.Input))
				assistantBlocks = append(assistantBlocks,
					anthropic.NewToolUseBlock(block.ID, block.Input, block.Name))

				// Десериализуем аргументы и вызываем MCP-инструмент
				var args map[string]any
				if err := json.Unmarshal(block.Input, &args); err != nil {
					log.Fatalf("unmarshal tool input: %v", err)
				}
				resultText := handleToolCall(ctx, session, block.Name, args)
				fmt.Printf("MCP -> result: %s\n", resultText)

				// tool_result привязывается к tool_use по ID блока
				toolResults = append(toolResults,
					anthropic.NewToolResultBlock(block.ID, resultText, false))
			}
		}

		// StopReason == "end_turn" или "max_tokens" — Claude закончил
		if resp.StopReason != anthropic.StopReasonToolUse {
			var texts []string
			for _, block := range resp.Content {
				if block.Type == "text" {
					texts = append(texts, block.Text)
				}
			}
			return strings.Join(texts, "\n")
		}

		// StopReason == "tool_use" — Claude ждёт результаты инструментов.
		// Добавляем assistant message и user message с результатами, продолжаем loop.
		messages = append(messages,
			anthropic.NewAssistantMessage(assistantBlocks...),
			anthropic.NewUserMessage(toolResults...),
		)
	}

	return "(превышен лимит итераций)"
}

// handleToolCall вызывает один MCP-инструмент и возвращает текстовый результат.
//
// Принимает имя инструмента и аргументы (map[string]any), отправляет их через
// session.CallTool (MCP JSON-RPC метод tools/call). Результат содержит массив
// Content-блоков — извлекаем текст из каждого TextContent и объединяем.
//
// В случае ошибки MCP возвращает строку "error: ..." — Claude получит её
// как tool_result и сможет сообщить об ошибке пользователю.
func handleToolCall(ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) string {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	// Content — интерфейс mcp.Content; приводим к *mcp.TextContent для извлечения текста
	var texts []string
	for _, c := range result.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, tc.Text)
		}
	}
	return strings.Join(texts, "\n")
}
