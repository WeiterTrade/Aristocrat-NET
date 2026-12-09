package main

// Сообщение для своих (Privat Version): показывается один раз после обновления.
// Новое сообщение — новый newsID и текст.

const (
	newsID   = "2026-12-chai"
	newsText = "Дорогие Бездельники, Никого ебать не надо. (Ты знаешь, кому это адресовано.) Эдик хорошей работы. В январе тебя хотят, позвать на чай!"
)

// pendingNewsLocked — текст, если его ещё не показывали ("" — нечего показывать). Вызывать под a.mu.
func (a *App) pendingNewsLocked() string {
	if edition != "edward" || a.s.NewsSeen == newsID {
		return ""
	}
	return newsText
}

func (a *App) pendingNews() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pendingNewsLocked()
}

// markNewsSeen — сообщение показано, больше не показывать.
func (a *App) markNewsSeen() {
	a.mu.Lock()
	a.s.NewsSeen = newsID
	a.mu.Unlock()
	a.save()
}
