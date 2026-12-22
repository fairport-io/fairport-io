#!/bin/bash
set -eu
cd "$(dirname "$0")/../charts/openebs"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export PATH="$tmp:$PATH" calls="$tmp/calls"
cat > "$tmp/docker" <<'MOCK'
#!/bin/bash
case "$1" in
    buildx) echo "Driver: docker-container" ;;
    login) cat >/dev/null ;;
    manifest) [[ $scenario == exists && -s $calls ]] ;;
    run)
        echo push >> "$calls"
        [[ $scenario == success ]] && exit 0
        [[ $scenario == retry && $(wc -l < "$calls") -eq 2 ]] && exit 0
        if [[ $scenario == denied ]]; then
            echo "unauthorized" >&2
        else
            echo 'Error: failed to perform "Tag" on destination: sha256:abcd: not found' >&2
        fi
        exit 1 ;;
    *) exit 1 ;;
esac
MOCK
printf '#!/bin/bash\nexit 0\n' > "$tmp/sleep"
chmod +x "$tmp/docker" "$tmp/sleep"
check() {
    : > "$calls"
    result=0
    scenario=$1 make deploy REGISTRY_USERNAME=test REGISTRY_PASSWORD=dummy OVERWRITE_ARTIFACT= > "$tmp/log" 2>&1 || result=$?
    [[ $result == "$2" && $(wc -l < "$calls") -eq $3 ]] || { cat "$tmp/log"; exit 1; }
}
check success 0 1
check retry 0 2
check denied 2 1
check exists 2 1
check persistent 2 2
