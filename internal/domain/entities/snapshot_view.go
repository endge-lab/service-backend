package entities

import "encoding/json"

// SnapshotView выбирает состав snapshot, который сервер отдаёт читателю.
type SnapshotView string

const (
	// SnapshotViewFull содержит весь snapshot. Его используют Configurator, перенос и прежние клиенты.
	SnapshotViewFull SnapshotView = ""
	// SnapshotViewApplication содержит только то, что нужно приложению для запуска:
	// без удалённых документов и без содержимого Mock, которое клиент догружает по необходимости.
	SnapshotViewApplication SnapshotView = "application"
)

const mockContentSourceCodeProvider = "code-provider"

// DeferMockContent убирает содержимое Mock и помечает документ, чтобы клиент отличал его от пустого.
// Документ с code-provider не меняется: его содержимое хранится в коде приложения.
func DeferMockContent(document map[string]any) {
	if document["contentSource"] == mockContentSourceCodeProvider {
		return
	}
	delete(document, "source")
	document["contentDeferred"] = true
}

// ApplicationSnapshot приводит сохранённый переносимый snapshot к SnapshotViewApplication.
// Остальные документы передаются без повторного кодирования.
func ApplicationSnapshot(raw json.RawMessage) (json.RawMessage, error) {
	var snapshot map[string]json.RawMessage
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, err
	}
	var documents map[string]json.RawMessage
	if err := json.Unmarshal(snapshot["documents"], &documents); err != nil {
		return nil, err
	}
	if len(documents[CollectionMocks]) == 0 {
		return raw, nil
	}
	var mocks []map[string]any
	if err := json.Unmarshal(documents[CollectionMocks], &mocks); err != nil {
		return nil, err
	}
	for _, mock := range mocks {
		DeferMockContent(mock)
	}
	var err error
	if documents[CollectionMocks], err = json.Marshal(mocks); err != nil {
		return nil, err
	}
	if snapshot["documents"], err = json.Marshal(documents); err != nil {
		return nil, err
	}
	return json.Marshal(snapshot)
}
