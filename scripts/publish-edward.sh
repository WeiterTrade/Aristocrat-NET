#!/usr/bin/env bash
# Edward Version и сборка разработчика → релиз приватного репозитория WeiterTrade/Aristocrat-NET-Edward.
# В публичном репозитории эти файлы не появляются (ни в релизах, ни среди файлов запуска Actions):
# внутри них код подключения к серверу.
#   publish-edward.sh <версия> <файлы…>
# Нужны: секрет EDWARD_UPLOAD_TOKEN (ключ на запись в приватный репозиторий) и PUBLISH=true (сборка ветки main).
set -euo pipefail
V="$1"; shift
REPO="WeiterTrade/Aristocrat-NET-Edward"
if [ "${PUBLISH:-}" != "true" ]; then
  echo "Сборка не из ветки main — Edward Version и сборка разработчика не публикуются"
  exit 0
fi
if [ -z "${EDWARD_UPLOAD_TOKEN:-}" ]; then
  echo "::warning::Секрет EDWARD_UPLOAD_TOKEN не задан — Edward Version и сборка разработчика не опубликованы"
  exit 0
fi
export GH_TOKEN="$EDWARD_UPLOAD_TOKEN"
# В пустом репозитории релиз не создать — сначала первый файл.
if ! gh api "repos/$REPO/commits?per_page=1" >/dev/null 2>&1; then
  C=$(printf '# Aristocrat NET — Edward Version\n\nЗакрытые сборки (Edward Version и сборка разработчика). Не публиковать.\n' | base64 | tr -d '\n')
  gh api -X PUT "repos/$REPO/contents/README.md" -f message="Aristocrat NET — Edward Version" -f content="$C" >/dev/null || true
fi
# Понятные названия файлов в релизе (как в публичном).
label() {
  case "$(basename "$1")" in
    AristocratNET-Edward-Setup-*.exe) echo "Aristocrat NET Edward (Windows 7 и новее)" ;;
    AristocratNET-Edward-Portable-*.zip) echo "Aristocrat NET Edward (Windows, без установки)" ;;
    AristocratNET-Edward-*-android-arm64-v8a.apk) echo "Aristocrat NET Edward (Android, смартфон)" ;;
    AristocratNET-Edward-*-android-armeabi-v7a.apk) echo "Aristocrat NET Edward (Android TV)" ;;
    # Универсальный APK — только чтобы сами обновились первые версии с автообновлением (они ищут его).
    AristocratNET-Edward-*-android-universal.apk) echo "Aristocrat NET Edward (Android, для автообновления старых версий)" ;;
    AristocratNET-Edward-*.deb) echo "Aristocrat NET Edward (Linux DEB)" ;;
    obhod-edward-*.tar.gz) echo "Aristocrat NET Edward (Linux, архив)" ;;
    AristocratNET-Dev-Setup-*.exe) echo "Aristocrat NET — сборка разработчика (Windows)" ;;
    AristocratNET-Dev-*.deb) echo "Aristocrat NET — сборка разработчика (Linux DEB)" ;;
    *) basename "$1" ;;
  esac
}
cat > edward-notes.md <<NOTES
Закрытая сборка Aristocrat NET $V — только для своих, никому не пересылать.

**Что скачать:**
- Windows 7, 8, 10, 11 — «Aristocrat NET Edward (Windows 7 и новее)»
- Windows без установки (на флешке) — «Aristocrat NET Edward (Windows, без установки)»
- Смартфоны и планшеты Android — «Aristocrat NET Edward (Android, смартфон)»
- Телевизоры и ТВ-приставки Android — «Aristocrat NET Edward (Android TV)»
- Ubuntu, Linux Mint, Debian — «Aristocrat NET Edward (Linux DEB)»
- Сервер и компьютер-выход — «Aristocrat NET — сборка разработчика (Windows)» или «(Linux DEB)»

Уже установленные программы обновятся сами: они проверяют новые версии раз в 12 часов.

Разработчик: Старый (Aristocrat TEAM)
NOTES
# Релиз создаёт первая из параллельных сборок, остальные дописывают в него свои файлы.
for i in 1 2 3 4 5; do
  gh release view "v$V" -R "$REPO" >/dev/null 2>&1 && break
  gh release create "v$V" -R "$REPO" --title "Aristocrat NET $V — Edward Version" \
    --notes-file edward-notes.md >/dev/null 2>&1 && break
  sleep $((i * 4))
done
# Описание — одинаковое у всех, на случай если релиз создан прежней версией сценария.
gh release edit "v$V" -R "$REPO" --title "Aristocrat NET $V — Edward Version" --notes-file edward-notes.md >/dev/null || true
args=()
for f in "$@"; do args+=("$f#$(label "$f")"); done
gh release upload "v$V" -R "$REPO" --clobber "${args[@]}"
echo "Опубликовано в $REPO (v$V): $*"
