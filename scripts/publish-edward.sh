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
# Релиз создаёт первая из параллельных сборок, остальные дописывают в него свои файлы.
for i in 1 2 3 4 5; do
  gh release view "v$V" -R "$REPO" >/dev/null 2>&1 && break
  gh release create "v$V" -R "$REPO" --title "Aristocrat NET $V — Edward Version" \
    --notes "Закрытая сборка $V: Edward Version и сборка разработчика. Разработчик: Старый (Aristocrat TEAM)." >/dev/null 2>&1 && break
  sleep $((i * 4))
done
gh release upload "v$V" -R "$REPO" --clobber "$@"
echo "Опубликовано в $REPO (v$V): $*"
