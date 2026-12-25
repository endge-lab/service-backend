package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/endge-lab/service-backend/internal/domain/entities"
	"github.com/endge-lab/service-backend/internal/usecase/modules"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"
)

// ServerName — имя реализации в ответе initialize.
const ServerName = "endge"

// Config — сведения, которые MCP показывает агенту: версия backend и адрес документации.
type Config struct {
	Service      string
	Version      string
	Env          string
	AgentDocsURL string
}

// permissions — набор инструментов изменения. Для персонального токена он сужается
// scope и флагами токена, поэтому агент не видит недоступных ему операций.
// token — запрос по персональному токену: административные коллекции (auth-profiles)
// токену недоступны (access_token_admin_forbidden), инструменты изменения их не предлагают.
type permissions struct {
	write, commit, delete, token, modules bool
	workspace                             workspaceTools
}

type workspaceTools int

const (
	workspaceToolsNone workspaceTools = iota
	workspaceToolsManage
	workspaceToolsPlatform
)

// permissionsFrom вычисляет набор по токену запроса; сессия пользователя получает все
// инструменты, а права проверяет роль в workspace внутри use case.
func permissionsFrom(ctx context.Context) permissions {
	token, ok := entities.AccessTokenFromContext(ctx)
	if !ok {
		return permissions{write: true, commit: true, delete: true, modules: modules.CanReadState(ctx)}
	}
	write := token.CanWrite()
	allowed := permissions{write: write, commit: write && token.CanCommit, delete: write && token.CanDelete, token: true, modules: modules.CanReadState(ctx)}
	if token.CanManageWorkspaces() {
		allowed.workspace = workspaceToolsManage
		if token.OwnerPlatformAdmin {
			allowed.workspace = workspaceToolsPlatform
		}
	}
	return allowed
}

// instructions — порядок работы и правила для агента; передаются клиенту в initialize.
func instructions(docs *docsSource) string {
	var text strings.Builder
	if docs != nil {
		fmt.Fprintf(&text, "Сначала прочитайте ресурс llms-agent (%s): ядро документации для агента — правила, коды ошибок, авторинг Source и все операции. Схемы тел — шаблон ресурса llms-full/api/{group}.txt, Source каждого типа — llms-full/reference/{type}.txt, любая страница — {path}.md.\n", docs.uri("llms-agent.txt"))
		fmt.Fprintf(&text, "Ответ resources/read не длиннее ≈%d тыс. символов: длинный файл приходит частями. Первая строка части — «[Часть N из M: <адрес>. Следующая: <адрес>?part=N+1]»; прочитайте все части по порядку (адрес с ?part=N читается тем же resources/read).\n", docsPartMaxChars/1000)
	}
	text.WriteString(`Инструменты работают с Endge Service Backend от имени владельца токена (или пользователя JWT) через те же use case, что REST API.
Порядок: endge_status → endge_list_workspaces → чтение (endge_get_workspace, endge_list_documents, endge_get_document) → изменение → endge_commit_plan.
Если токен выпущен на один workspace, параметр workspace можно опустить. С токеном на все доступные workspace или JWT передавайте identity явным параметром workspace.
Общие модули действуют на весь Backend. Каталог endge_list_modules не содержит исходников. При наличии endge_get_module_state прочитайте состояние и changeSequence. Для документов модуля используйте endge_get_module_document и endge_update_module_document, а не инструменты workspace. Изменения сразу видны подписчикам. Перед изменением проверьте endge_module_usage. Публикация кода, перенос, удаление, откат и коммит требуют явного поручения. См. agents/modules.md.
Управление workspace доступно токену с отдельным флагом и текущими правами владельца. Для изменения и архивации берите revision из endge_list_workspaces, для восстановления — из endge_list_workspace_archive.
Документы описываются полем source на DSL Endge (defineQuery, defineComponent и т. д.). Перед созданием прочитайте похожий документ той же коллекции или проверенный пример (страница agents/document-examples.md); текущее значение поля версии формата коллекции (sourceVersion или modelVersion) и другие обязательные поля указаны в описании endge_create_document.
Профили авторизации (auth-profiles) меняет только пользователь с ролью Admin: персональному токену они недоступны (access_token_admin_forbidden). Без профиля указывайте в Query и Stream auth: { mode: 'inherit' } или попросите пользователя создать профиль в Configurator.
Фасеты и их документы (тенанты, регионы) — коллекции facets и facet-documents тех же инструментов; для facet-documents передавайте facetIdentity.
Изменение, удаление и восстановление требуют текущей revision; при revision_conflict перечитайте документ. Откат к прошлой версии: endge_document_revisions → endge_get_revision → endge_restore_revision.
Несколько документов в одну папку переносит endge_move_documents одной транзакцией; endge_update_document с folderIdentity — для одного документа.
Изменения агента помечаются токеном в истории ревизий. Удаление и коммит выполняйте только по явной просьбе пользователя; перед коммитом покажите план (endge_commit_plan перечисляет документы). История коммитов — endge_list_commits, изменения коммита — endge_get_commit.
Ошибка инструмента содержит code backend, HTTP-статус и подсказку hint.`)
	if links := docs.links(); links != nil {
		text.WriteString("\nДокументация для агентов (ресурсы MCP):")
		for _, link := range links {
			fmt.Fprintf(&text, "\n- %s: %s", link["title"], link["url"])
		}
	}
	return text.String()
}

// newServer собирает MCP-сервер с инструментами, разрешёнными набором permissions.
// Сервер не хранит состояния запроса и переиспользуется всеми запросами с тем же набором.
func newServer(cfg Config, useCases UseCases, contracts Contracts, logger *zap.Logger, allowed permissions, docs *docsSource) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: ServerName, Title: "Endge Service Backend", Version: cfg.Version}, &mcp.ServerOptions{Instructions: instructions(docs)})
	t := &tools{cfg: cfg, useCases: useCases, contracts: contracts, logger: logger, docs: docs, allowed: allowed}
	t.registerReadTools(server)
	if t.useCases.Modules != nil {
		t.registerModuleTools(server)
	}
	if allowed.write {
		t.registerWriteTools(server)
	}
	if allowed.delete {
		t.registerDeleteTool(server)
	}
	if allowed.commit {
		t.registerCommitTool(server)
	}
	if allowed.workspace != workspaceToolsNone {
		t.registerWorkspaceTools(server)
	}
	docs.register(server)
	return server
}

// inputSchema выводит JSON Schema из структуры входа и уточняет её (enum, пределы, значения по умолчанию).
func inputSchema[In any](customize func(properties map[string]*jsonschema.Schema)) *jsonschema.Schema {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("mcp input schema: %v", err))
	}
	if customize != nil {
		customize(schema.Properties)
	}
	return schema
}

// rawDefault кодирует значение по умолчанию для схемы.
func rawDefault(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func intRange(minimum, maximum float64) (*float64, *float64) { return &minimum, &maximum }
