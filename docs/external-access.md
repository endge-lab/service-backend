# Внешние права

Начиная с backend `0.17.0`, источник назначений выбирается конфигурацией при
запуске. При отсутствии стандартного файла и `ACCESS_CONFIG_FILE` действует
`local`. Валидный файл включает `external`. Локальных override во внешнем режиме
нет. Frontend может прочитать режим из session response; новый интерфейс прав
реализуется отдельно.

## Настройка

1. В локальном режиме создайте workspace, используемые в правилах.
2. Настройте OIDC issuer, JWKS, audience и browser login через существующие
   `AUTH_*`. `AUTH_MODE` и `AUTH_LOGIN_ADAPTER` должны быть `oidc`.
3. Скопируйте [endge-access.example.yaml](../endge-access.example.yaml) в
   `endge-access.yaml` рядом с бинарником либо задайте `ACCESS_CONFIG_FILE` с
   абсолютным путём. Имя `.example.yaml` само по себе режим не включает.
4. Замените provider ID, название источника, identity workspace и имена claims
   на значения своей среды. `provider` должен совпасть с `AUTH_PROVIDER_ID`.
5. Перезапустите все экземпляры backend, работающие с одной БД, с одинаковой
   конфигурацией. Смешивать режимы и версии правил на разных экземплярах нельзя.

Пример запуска:

```bash
ACCESS_CONFIG_FILE=/etc/endge/endge-access.yaml /opt/endge/service-backend
```

Файл не содержит пользователей, токенов или credentials. Его правила хранятся
в памяти процесса и не перечитываются на каждом запросе. Явный отсутствующий
путь, нечитабельный или пустой файл, неизвестные поля/версия/адаптер,
дублирующиеся YAML-ключи и неверные типы завершают запуск ошибкой. При отсутствии
env override только действительно отсутствующий стандартный файл означает
локальный режим; сломанная символическая ссылка не считается отсутствием.
YAML aliases, merge keys и `null` не поддерживаются.

## Конфигурация для отдельной среды

Имя файла можно выбрать самостоятельно. Например, создайте рядом с
`endge-access.example.yaml` файл `endge-access.development.yaml`, настройте
provider и правила своей среды и укажите в `.env.development` абсолютный путь:

```dotenv
ACCESS_CONFIG_FILE=/absolute/path/service-backend/endge-access.development.yaml
```

Сам `.env.development` уже исключён из Git. Локальный YAML исключается отдельно:

```text
/endge-access.development.yaml
```

Постфикс `development` не запускает автоматический поиск: файл выбирает
`ACCESS_CONFIG_FILE`. Для production можно аналогично указать другой файл.
Загружается один полный YAML, без объединения с `endge-access.yaml`; изменения
применяются после перезапуска. Значение `provider` должно совпадать с
`AUTH_PROVIDER_ID` выбранной среды. Отсутствующий или некорректный явно указанный
файл завершает запуск ошибкой. Не включайте заготовку с `rules: []`, если
не требуется удалить все назначения при синхронизации пользователя.

## Несколько OIDC issuer

`AUTH_OIDC_ISSUERS` задаёт JSON-массив доверенных issuer и заменяет
`AUTH_PROVIDER_ID`, `AUTH_ISSUER`, `AUTH_JWKS_URL`, `AUTH_ALLOWED_AUDIENCES` и
`AUTH_PLATFORM_ADMIN_*` при запуске с этим массивом. Без него действует
конфигурация одного провайдера из отдельных переменных. Идентификаторы
`providerId` и адреса `issuer` уникальны. Существующему issuer следует сохранить
его `providerId`, чтобы продолжать использовать его записи пользователей.

```dotenv
AUTH_MODE=oidc
AUTH_OIDC_ISSUERS='[{"providerId":"primary","issuer":"https://login.example.com/realms/main","jwksUrl":"https://login.example.com/realms/main/keys","allowedAudiences":["endge-configurator"]},{"providerId":"partner","issuer":"https://partner.example.org/oidc","jwksUrl":"https://partner.example.org/oidc/jwks","allowedAudiences":["workspace-reader"]}]'
```

Backend использует `iss` для выбора настроенной записи и проверяет JWT по
подписи, issuer, audience и сроку действия. Ключи обновляются отдельно для
каждого issuer. `AUTH_ALLOWED_ALGORITHMS` и имена claims общие для всех записей.
В локальном режиме списки `platformAdminSubjects` и `platformAdminGroups` задают
администраторов отдельно для каждой записи. Браузерный вход Конфигуратора
задаётся существующими настройками `AUTH_LOGIN_ADAPTER`, `AUTH_AUTHORIZATION_URL`
и `AUTH_TOKEN_URL`.

В external-режиме задайте `providers` вместо верхнеуровневых `provider` и
`rules`. Для каждого доверенного `providerId` укажите одну запись с правилами:

```yaml
version: 1
adapter: oidc
displayName: Workspace access
claimsSource: access_token
providers:
  - provider: primary
    rules:
      - id: workspace-admins
        when: {path: /groups, contains: workspace-admins}
        grant: {scope: workspace, workspace: operations, role: admin}
  - provider: partner
    rules:
      - id: workspace-readers
        when: {path: /groups, contains: workspace-readers}
        grant: {scope: workspace, workspace: operations, role: viewer}
```

Вычисление прав и актуальность сохранённого снимка привязаны к проверенному
провайдеру. Все экземпляры одного Backend должны использовать одинаковый
набор доверенных issuer и правил при выкладке.

## Правила

Поддерживаются `version: 1`, `adapter: oidc`, `claimsSource: access_token` и правила
одного или нескольких провайдеров. Каждый элемент `rules` содержит уникальный
в пределах провайдера `id`, условие `when` и
назначение `grant`. `rules: []` разрешён: любой корректно аутентифицированный
пользователь получает пустой набор прав.

`when.path` — JSON Pointer, например `/resource_access/endge-configurator/roles`
или `/abac/configurator/workspaces/operations/edit`. Escape `~1` означает `/`,
`~0` — `~`; wildcard и автоматического поиска по дереву нет. Поддерживается
ровно один оператор:

- `contains` проверяет точное наличие строки в массиве строк;
- `equals` сравнивает строку, boolean или число с сохранением типа.

Отсутствующий claim, неподходящий тип или несовпавшее значение не дают роль.
`true` отличается от строки `"true"`. Все правила проверяются независимо от
порядка. Для одного workspace выбирается `admin > editor > viewer`.

`scope: platform` принимает только `role: admin`, без `workspace`. Это
Platform Admin с доступом ко всем workspace. `scope: workspace` требует
identity существующего активного workspace и одну из трёх ролей. Workspace
Admin не становится Platform Admin, а Viewer не ограничивает общую роль
Platform Admin. Неизвестный или неактивный workspace в совпавшем правиле
прерывает синхронизацию целиком.

## Вход, refresh и Bearer

При browser login backend отдельно проверяет identity и access token и
сопоставляет provider, issuer и subject. Для маппинга используется access token,
даже если identity получена из ID token. Callback синхронизирует назначения до
выдачи cookie. Refresh обновляет проверенный снимок до следующего защищённого
запроса. Bearer проходит ту же проверку и синхронизацию.

Access token должен пройти проверки подписи, алгоритма, issuer, audience,
`kid`, subject и `exp`, а также содержать `iat`. Отсутствующий `iat`, истёкший
токен или `iat` более чем на 30 секунд в будущем отклоняются. Настройте provider
так, чтобы требуемые claims попадали в access token и обновлялись при refresh.
Raw access token и исходные claims не сохраняются в БД и не возвращаются UI.
В server session сохраняется только производный маппинг с его версией,
временем выдачи/истечения токена и SHA-256 fingerprint.

Транзакция подготовки текущего пользователя сериализует запросы одной identity
через блокировку строки `service_users`. В ней заменяются `access_grants`,
совместимая проекция `workspace_memberships` и watermark `external_access_states`.
При ошибке запись откатывается, защищённый запрос не продолжает работу со
старыми ролями. Набор другого пользователя не изменяется.

Повторный запрос с тем же обработанным токеном не переписывает назначения.
Действующий токен с более ранним `iat` принимается при совпадении версии
политики и рассчитанных прав. Назначения и сохранённое время выдачи при этом
не меняются. В остальных случаях более ранний `iat` получает
`403 external_access_stale`. Cookie-сессия Configurator в этом случае однократно
получает новый проверенный access token через refresh и повторяет подготовку
доступа до защищённой операции. Если refresh не удался, нужен новый вход;
Bearer-клиент должен самостоятельно обновить токен. Два разных токена
с одинаковым `iat`, но разными итоговыми правами при тех же правилах, дают
`403 external_access_ambiguous`; порядок доставки не выбирает победителя.
Нужно получить токен с более поздним `iat`. Это явная граница для провайдеров,
выдающих несколько токенов в одну секунду.

Проверка JWT локальна: изменение прав у provider не отзывает уже выданный токен
мгновенно. Допустимая задержка ограничена его сроком действия; новый токен
применяет изменённые права. Длительные Bridge-соединения сохраняют существующую
проверку expiry и текущей роли перед операциями; heartbeat не продлевает доступ.

## Персональные токены агентов

Персональный токен (`Authorization: Bearer endge_pat_…`) не содержит claims
провайдера и не запускает синхронизацию. Права владельца берутся из последней
сохранённой проекции `access_grants`, сделанной при его входе или Bearer-запросе;
токен сужает их до выбранных прав. Область — один workspace или все
доступные владельцу, включая те, к которым он получит доступ позже. Токен
`write` на все workspace может получить явный флаг `manageWorkspaces` для
управления жизненным циклом workspace через MCP. Если провайдер отозвал роль, она
перестанет действовать для токена после следующей синхронизации владельца;
для немедленного отключения отзовите токен (`DELETE /api/v1/access-tokens/{id}`)
или деактивируйте пользователя. Срок токена ограничен `ACCESS_TOKEN_MAX_TTL`
(по умолчанию и не более 365 дней).

Роль в workspace через токен не выше `editor`, поэтому коммит (`POST
/api/v1/commits` и MCP `endge_commit`) проверяется отдельно: токен со scope
`write` и флагом `commit` коммитит, только если его владелец сейчас Admin этого
workspace или Platform Admin (права токена не выше прав человека). Без флага —
`403 access_token_commit_forbidden`, владелец без роли Admin —
`403 access_token_owner_admin_required`. Автором коммита остаётся владелец.
Для токена на один workspace роль Admin проверяется и при выпуске
(`POST /api/v1/access-tokens`). MCP показывает `endge_commit` токену на все
workspace с флагом `commit`, если у владельца есть роль Admin хотя бы в одном
доступном workspace. Роль в выбранном workspace проверяется при вызове
инструмента. Platform Admin считается Admin во всех workspace.

Создание workspace через MCP требует `manageWorkspaces` и роли Platform
Admin у владельца. Изменение, архивирование и восстановление требуют этого
флага и роли Admin соответствующего workspace. Токены по-прежнему не
принимаются REST-маршрутами `/api/v1/workspaces`.

### Общие модули через MCP

Если владелец — Platform Admin, его токен с `allWorkspaces: true` открывает
общие модули Backend через MCP. Это относится также к ранее выданным токенам.
При `read` агент видит внутренние документы, артефакты и историю. При `write`
может создавать и менять модули, включая исполняемый код. Для коммитов
и публикации версий нужен `commit`, для удаления и отключения нужен `delete`,
для переноса в модуль и отката истории нужны оба флага. Изменения видны
всем подписчикам сразу. Для ограниченного доступа выдайте токен на один workspace.

`manageWorkspaces` регулирует жизненный цикл workspace отдельно. Проверяется
сохранённая роль владельца при каждом запросе. REST `/api/v1/modules`
для токенов остаётся закрытым. В ревизиях и коммитах модуля видны имя
и идентификатор токена без секрета.

## API и переходы режима

Режим отражается в `GET /api/session/me` (и существующих alias session endpoint):

```json
{
  "accessManagement": {
    "mode": "external",
    "sourceName": "Корпоративный Keycloak",
    "lastSynchronizedAt": "2026-09-09T09:05:00Z"
  }
}
```

Это фрагмент ответа. Пользователь и эффективные роли остаются в существующих
`user`, `platformAdmin`, `workspaces`. В local возвращается `{"mode":"local"}`.
Метаданные синхронизации относятся только к текущему пользователю.

В external публичные use case `Put/Delete/Bulk` назначений и
`PutMembership/DeleteMembership` возвращают `403 access_managed_externally`.
Workspace import/restore переносит документы и не содержит memberships или
access grants; отдельного обходного пути назначения через snapshot нет.
Редактирование остальных документов продолжает зависеть от существующих ролей.

После изменения YAML старая cookie-сессия должна получить новый access token
через refresh или пройти вход заново. Bearer заново проверяется и маппится по
текущим правилам; старый watermark не разрешает откат к более раннему токену.

При `local → external` первый допущенный запрос заменяет локальные назначения
снимком внешних прав. При `external → local` последний сохранённый набор
становится редактируемым локальным набором. Автоматический bootstrap не создаёт
аварийного администратора, если в БД уже есть история внешней синхронизации.
До отключения external убедитесь, что сохранён действующий Platform Admin.
Явные legacy `AUTH_PLATFORM_ADMIN_*` снова действуют по правилам local.
Локальная правка назначений инвалидирует прежний маркер применения: при
возврате в external даже тот же токен заново заменит изменённые локальные роли.

Миграция `000061_external_access.sql` добавляет только внутреннее состояние auth;
схема переносимого workspace не меняется. Откат этой миграции не удаляет сами
access grants. Настройка реального Keycloak и проверка ingress выполняются
отдельно от локальных тестов с тестовым OIDC provider.
