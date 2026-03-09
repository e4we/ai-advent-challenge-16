// server/main.go — минимальный MCP-сервер (stdio) на Go.
//
// Регистрирует два инструмента:
//   - get_weather  — «погода» для города
//   - add_numbers  — сложение двух чисел
//
// Запускается клиентом как дочерний процесс.

package main

import (
	"context"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------- параметры инструментов ----------

// WeatherArgs — аргументы инструмента get_weather.
// Тег json задаёт имя поля в JSON-схеме, тег jsonschema — описание параметра.
// MCP SDK автоматически генерирует JSON Schema из этой структуры
// и использует её для валидации входящих вызовов.
type WeatherArgs struct {
	City string `json:"city" jsonschema:"Название города"`
}

// AddArgs — аргументы инструмента add_numbers.
// Оба поля обязательны (не указатели), поэтому MCP SDK добавит их в массив "required"
// генерируемой JSON Schema.
type AddArgs struct {
	A float64 `json:"a" jsonschema:"Первое число"`
	B float64 `json:"b" jsonschema:"Второе число"`
}

// ---------- обработчики ----------

// handleWeather — обработчик MCP-инструмента get_weather.
//
// Сигнатура соответствует требованиям mcp.AddTool — generic-функция с тремя параметрами:
//   - ctx    — контекст запроса, позволяет отменить долгие операции
//   - ss     — серверная сессия MCP; через неё можно отправлять уведомления клиенту
//              (в этом обработчике не используется)
//   - params — типизированные параметры вызова: CallToolParamsFor[WeatherArgs] автоматически
//              десериализует JSON-аргументы клиента в структуру WeatherArgs
//
// Возвращает CallToolResultFor[any] с текстовым контентом (TextContent).
// В реальном приложении здесь был бы вызов внешнего API погоды.
func handleWeather(
	ctx context.Context,
	ss *mcp.ServerSession,
	params *mcp.CallToolParamsFor[WeatherArgs],
) (*mcp.CallToolResultFor[any], error) {
	text := fmt.Sprintf("Погода в %s: +22 °C, солнечно ☀️", params.Arguments.City)
	return &mcp.CallToolResultFor[any]{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil
}

// handleAdd — обработчик MCP-инструмента add_numbers.
//
// Сигнатура соответствует требованиям mcp.AddTool — generic-функция с тремя параметрами:
//   - ctx    — контекст запроса, позволяет отменить долгие операции
//   - ss     — серверная сессия MCP; через неё можно отправлять уведомления клиенту
//              (в этом обработчике не используется)
//   - params — типизированные параметры вызова: CallToolParamsFor[AddArgs] автоматически
//              десериализует JSON-аргументы клиента в структуру AddArgs
//
// Возвращает CallToolResultFor[any] с текстовым контентом (TextContent).
// Параметр типа [any] означает, что поле Meta результата не типизировано.
func handleAdd(
	ctx context.Context,
	ss *mcp.ServerSession,
	params *mcp.CallToolParamsFor[AddArgs],
) (*mcp.CallToolResultFor[any], error) {
	result := params.Arguments.A + params.Arguments.B
	text := fmt.Sprintf("Результат: %.4g + %.4g = %.4g",
		params.Arguments.A, params.Arguments.B, result)
	return &mcp.CallToolResultFor[any]{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil
}

// ---------- main ----------

// main — точка входа MCP-сервера.
//
// Создаёт экземпляр сервера с метаданными (имя, версия), регистрирует инструменты
// через mcp.AddTool и запускает сервер на stdio-транспорте.
//
// mcp.AddTool — generic-функция, которая связывает описание инструмента (Tool)
// с типизированным обработчиком. SDK автоматически генерирует JSON Schema
// из структуры аргументов (WeatherArgs, AddArgs) и подставляет её в InputSchema.
//
// StdioTransport означает, что сервер читает JSON-RPC запросы из stdin
// и пишет ответы в stdout. Клиент запускает этот процесс как subprocess.
func main() {
	server := mcp.NewServer(
		&mcp.Implementation{Name: "demo-server", Version: "1.0.0"},
		nil,
	)

	// Регистрируем инструменты. Второй аргумент — метаданные (имя, описание),
	// третий — обработчик. InputSchema генерируется автоматически из типа аргументов.
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_weather",
		Description: "Возвращает текущую погоду для указанного города",
	}, handleWeather)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "add_numbers",
		Description: "Складывает два числа и возвращает результат",
	}, handleAdd)

	// StdioTransport: stdin/stdout как JSON-RPC канал.
	// server.Run блокируется до завершения соединения.
	transport := mcp.NewStdioTransport()
	if err := server.Run(context.Background(), transport); err != nil {
		log.Fatalf("Сервер завершился с ошибкой: %v", err)
	}
}
