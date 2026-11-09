#!/bin/sh
# No Node/Python/jq is needed in the nginx runtime image.
set -eu
test -x /start-safe.sh
grep -Fq '/etc/nginx/templates/safe.conf.template' /start-safe.sh
cd /usr/share/nginx/html
sha256sum -c /tmp/manual-build/assets.sha256
cd /etc/nginx/templates
sha256sum -c /tmp/manual-build/nginx.sha256
revision=$(cat /tmp/manual-build/revision)
case "$revision" in ''|*[!A-Za-z0-9-]*) echo 'Invalid manual version' >&2; exit 1;; esac
for name in index.html index.en.html; do
    grep -Fq "name=\"primus-user-manual-version\" content=\"$revision\"" "/usr/share/nginx/html/manuals/user/$name"
done
echo "USER_MANUAL_IMAGE_CHECK_PASSED $revision"
