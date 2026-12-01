#!/usr/bin/env bash
# Релиз для всех в публичном репозитории: «Aristocrat NET <версия>» с понятными названиями файлов.
#   publish-release.sh <версия> <папка с файлами>
set -euo pipefail
V="$1"; D="$2"
pick() { ls $1 2>/dev/null | head -1; }
args=()
add() { # файл, подпись
  local f; f=$(pick "$1")
  if [ -n "$f" ]; then args+=("$f#$2"); else echo "::warning::Нет файла $1"; fi
}
add "$D/AristocratNET-Setup-$V.exe" "Aristocrat NET (Windows 7 и новее)"
add "$D/AristocratNET-Portable-$V-windows.zip" "Aristocrat NET (Windows, без установки)"
add "$D/AristocratNET-$V-android-arm64-v8a.apk" "Aristocrat NET (Android, смартфон)"
add "$D/AristocratNET-$V-android-armeabi-v7a.apk" "Aristocrat NET (Android TV)"
add "$D/obhod_${V}*_amd64.deb" "Aristocrat NET (Linux DEB)"
add "$D/obhod-${V}*.x86_64.rpm" "Aristocrat NET (Linux RPM)"
add "$D/obhod-$V-linux-amd64.tar.gz" "Aristocrat NET (Linux, архив)"
cat > notes.md <<NOTES
Обход блокировок для Android (телефоны и Android TV), Windows 7–11 и Linux.

**Что скачать:**
- Windows 7, 8, 10, 11 — «Aristocrat NET (Windows 7 и новее)»
- Windows без установки (на флешке) — «Aristocrat NET (Windows, без установки)»: распакуйте zip и запустите Obhod.exe
- Смартфоны и планшеты Android — «Aristocrat NET (Android, смартфон)»
- Телевизоры и ТВ-приставки Android — «Aristocrat NET (Android TV)»
- Ubuntu, Linux Mint, Debian — «Aristocrat NET (Linux DEB)»
- Fedora — «Aristocrat NET (Linux RPM)»

Уже установленная программа обновится сама: она проверяет новые версии раз в 12 часов.

Разработчик: Aristocrat TEAM
NOTES
gh release create "v$V" --target "${GITHUB_SHA}" --title "Aristocrat NET $V" --notes-file notes.md --latest "${args[@]}"
