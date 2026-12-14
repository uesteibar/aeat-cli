#!/bin/sh
# Install aeat on Linux or macOS from the GitHub releases of uesteibar/aeat-cli:
#
#   curl -fsSL https://raw.githubusercontent.com/uesteibar/aeat-cli/main/install.sh | sh
#
# This script is for the first install. Later versions come with
#
#   sudo aeat update
#
# which checks the SHA-256 over HTTPS and keeps the previous binary for a
# rollback.
#
# It needs curl and sha256sum (shasum on macOS). It downloads two assets
# of one release over HTTPS: aeat_<os>_<arch> and SHA256SUMS. It checks
# the hash of the binary against SHA256SUMS. When gh is installed, it also
# runs gh attestation verify and stops on failure; without gh it says in
# one line that provenance was not checked and goes on with HTTPS and
# SHA-256. It installs the binary at /usr/local/bin/aeat as a file of root
# (root:root, root:wheel on macOS, 0755), always with sudo unless root
# runs it, checks the hash again after copying to the root-owned file, and
# writes /usr/local/lib/aeat/installed-by so that aeat update knows how
# the binary came. Before it writes or runs anything as root it checks
# that only root can change /usr/local/bin, /usr/local/bin/aeat,
# /usr/local/lib/aeat and the folders on the way to them.
#
# On a Mac that is set up, the keychain lets only the installed binary use
# the key, so a binary copied in its place could not. There the script
# copies nothing into /usr/local/bin: it stages the verified files in a
# folder that only root reads and hands them to
# sudo aeat update --from DIR --version TAG, which authorizes the new
# binary before the swap.
#
# AEAT_VERSION      a release tag; default: the newest release, pre-releases included.
# AEAT_INSTALL_DIR  the folder instead of /usr/local/bin (for tests); never sudo.
#
# The work is in main, called on the last line: sh reads the whole script
# before it runs any of it, also when the script comes through a pipe.
set -eu

repo=uesteibar/aeat-cli
release_workflow=$repo/.github/workflows/release.yml
api_releases="https://api.github.com/repos/$repo/releases?per_page=1"
download_base=https://github.com/$repo/releases/download
default_dir=/usr/local/bin
broker_unit=aeat-broker.service
daemon_label=io.github.uesteibar.aeat-broker
daemon_plist=/Library/LaunchDaemons/$daemon_label.plist
quarantine=com.apple.quarantine
sums=SHA256SUMS
cert_hint=/dev/shm/tu-certificado.p12
cert_hint_mac=tu-certificado.p12
lib_dir=/usr/local/lib/aeat
marker=installed-by

tmp=
stage=
staged_bin=
sudo=

cleanup() {
	if [ -n "$staged_bin" ]; then
		$sudo rm -f "$staged_bin"
	fi
	if [ -n "$stage" ]; then
		$sudo rm -rf "$stage"
	fi
	if [ -n "$tmp" ]; then
		rm -rf "$tmp"
	fi
}

# sha256 prints the SHA-256 of the file $2 and its name, with sha256sum
# or, on macOS, shasum, run through $1: nothing, or sudo for a file that
# only root reads.
sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		$1 sha256sum "$2"
	else
		$1 shasum -a 256 "$2"
	fi
}

# mac_set_up tells whether setup made the LaunchDaemon of the broker.
mac_set_up() {
	[ -f "$daemon_plist" ] || launchctl print "system/$daemon_label" >/dev/null 2>&1
}

# next_on_client says what comes next on a machine whose broker is elsewhere.
next_on_client() {
	echo
	echo "En una máquina que usa un broker que está en otra, pídele acceso"
	echo "(HOST es la dirección de la máquina que guarda el certificado):"
	echo "  aeat connect HOST"
}

die() {
	printf '✗ %s\n' "$*" >&2
	exit 1
}

# check_path stops the script when a user other than $who (uid $who_uid)
# can change $1: a link, a path of another user, or one that the group or
# others can write. A path that does not exist is fine: root makes it.
check_path() {
	[ -e "$1" ] || [ -L "$1" ] || return 0
	info=$(ls -ldn -- "$1") || die "No se pudo leer $1. No se instala nada."
	mode=${info%% *}
	uid=$(printf '%s\n' "$info" | awk '{ print $3 }')
	case $mode in
	l*) die "$1 es un enlace: otro usuario podría cambiar adónde lleva. No se instala nada." ;;
	esac
	[ "$uid" = "$who_uid" ] ||
		die "$1 no es de $who: su dueño podría poner otro programa donde se ejecuta aeat. Corrígelo con: sudo chown $who $1. No se instala nada."
	case $mode in
	?????w* | ????????w*)
		die "El grupo u otros usuarios pueden escribir en $1: podrían poner otro programa donde se ejecuta aeat. Corrígelo con: sudo chmod go-w $1. No se instala nada."
		;;
	esac
}

# check_tree runs check_path on the folder $1 and on every folder above
# it. A link on the way leads through other folders: those too.
check_tree() {
	p=$1
	while :; do
		[ -L "$p" ] || check_path "$p"
		[ "$p" != / ] || break
		p=${p%/*}
		p=${p:-/}
	done
	p=$1
	while [ ! -d "$p" ]; do
		p=${p%/*}
		p=${p:-/}
	done
	real=$(cd -P -- "$p" && pwd -P) || die "No se pudo leer $p. No se instala nada."
	if [ "$real" != "$p" ]; then
		check_tree "$real"
	fi
}

# valid_tag fails for an empty tag, one that starts with a hyphen, and
# one with a character that a tag of this repository does not have.
valid_tag() {
	case $1 in
	'' | -* | *[!A-Za-z0-9._+-]*) return 1 ;;
	esac
}

main() {
	if [ $# -gt 0 ]; then
		die "install.sh no acepta argumentos: $1"
	fi
	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "aeat funciona en Linux con systemd y en macOS, no en este sistema." ;;
	esac
	machine=$(uname -m)
	case $machine in
	x86_64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "No hay binario de aeat para la arquitectura $machine; solo para x86_64 y arm64 (aarch64)." ;;
	esac
	if [ -n "${AEAT_VERSION:-}" ] && ! valid_tag "$AEAT_VERSION"; then
		die "AEAT_VERSION no es un tag válido: $AEAT_VERSION"
	fi
	if ! command -v curl >/dev/null 2>&1; then
		die "Falta curl; hace falta para descargar la release."
	fi
	if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
		die "Falta sha256sum (coreutils) o shasum; hace falta para comprobar el binario."
	fi

	if [ -n "${AEAT_VERSION:-}" ]; then
		version=$AEAT_VERSION
	else
		api_json=$(curl -fsSL --proto '=https' --tlsv1.2 -H "Accept: application/vnd.github+json" \
			"$api_releases" </dev/null) ||
			die "No se pudo leer la lista de releases de $repo con curl."
		version=$(printf '%s\n' "$api_json" | awk '
			match($0, /"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"/) {
				s = substr($0, RSTART, RLENGTH)
				sub(/^"tag_name"[[:space:]]*:[[:space:]]*"/, "", s)
				sub(/"$/, "", s)
				print s
				exit
			}
		')
		[ -n "$version" ] || die "$repo no tiene ninguna release."
		valid_tag "$version" || die "GitHub devolvió un tag inesperado: $version"
	fi

	asset=aeat_${os}_$arch
	tmp=$(mktemp -d)
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM

	echo "Descargando $asset de la release $version de ${repo}…"
	curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/$asset" "$download_base/$version/$asset" </dev/null ||
		die "No se pudo descargar $asset de la release $version de $repo."
	curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/$sums" "$download_base/$version/$sums" </dev/null ||
		die "No se pudo descargar $sums de la release $version de $repo."

	want=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/$sums")
	[ -n "$want" ] || die "$sums de la release $version no tiene la línea de $asset. No se instala nada."
	# No pipe: a failure of sha256sum must stop the script.
	got=$(sha256 "" "$tmp/$asset")
	got=${got%% *}
	[ "$got" = "$want" ] || die "El SHA-256 de $asset no coincide con $sums. No se instala nada."
	echo "✓ SHA-256 comprobado con $sums"

	# When gh is installed, check the GitHub build attestation and stop on
	# failure. Without gh, say so in one line and go on with HTTPS and SHA-256.
	if command -v gh >/dev/null 2>&1; then
		gh attestation verify "$tmp/$asset" --repo "$repo" --signer-workflow "$release_workflow" \
			--source-ref "refs/tags/$version" >/dev/null </dev/null ||
			die "No se pudo comprobar la procedencia de $asset de la release $version con gh attestation verify. Ejecuta 'gh auth login' o actualiza gh. No se instala nada."
		echo "✓ Procedencia comprobada: lo compiló el workflow de releases de $repo desde el tag $version"
	else
		echo "⚠ Procedencia sin comprobar (falta gh): se sigue con HTTPS y SHA-256." >&2
	fi

	# curl sets no quarantine; macOS would refuse to run a binary that had
	# one, without a Developer ID. The hash is checked, so the attribute
	# goes, with one line.
	if [ "$os" = darwin ] && command -v xattr >/dev/null 2>&1 &&
		xattr -p "$quarantine" "$tmp/$asset" >/dev/null 2>&1; then
		xattr -d "$quarantine" "$tmp/$asset" || die "No se pudo quitar $quarantine de $asset."
		echo "⚠ $asset traía el atributo $quarantine; se ha quitado." >&2
	fi

	dir=${AEAT_INSTALL_DIR:-$default_dir}
	sudo=
	owner=
	# Root runs what is in these paths: only root may change them. A
	# folder of the tests belongs to the user who runs them.
	stage_parent=${TMPDIR:-/tmp}
	if [ -n "${AEAT_INSTALL_DIR:-}" ]; then
		who=$(id -u)
		who_uid=$who
		check_path "$dir"
		check_path "$dir/aeat"
	else
		who=root
		who_uid=0
		check_tree "$dir"
		check_path "$dir/aeat"
		check_tree "$lib_dir"
		# The temporary folder of root is where others cannot rename it.
		stage_parent=/tmp
	fi
	if [ -z "${AEAT_INSTALL_DIR:-}" ]; then
		# The broker runs this file with the certificate: it belongs to
		# root, also when this user can write in the folder.
		owner='-o root -g root'
		if [ "$os" = darwin ]; then
			owner='-o root -g wheel'
		fi
		if [ "$(id -u)" != 0 ]; then
			command -v sudo >/dev/null 2>&1 || die "Para instalar aeat en $dir como root hace falta sudo, y no está."
			echo "Para instalar aeat en $dir hace falta sudo: te pedirá tu contraseña."
			sudo=sudo
		fi
	fi
	# On a Mac that is set up only the installed binary can authorize the
	# new one in the keychain. Copy the checked files into a folder that
	# only root reads (mktemp makes it 0700) and check the hash again
	# before handing it to aeat update.
	if [ "$os" = darwin ] && [ -x "$dir/aeat" ] && mac_set_up; then
		echo "aeat ya está configurado en este Mac: el binario instalado autoriza el nuevo en el llavero y lo instala."
		stage=$($sudo mktemp -d "$stage_parent/aeat-install.XXXXXX") ||
			die "No se pudo crear la carpeta temporal de instalación."
		# shellcheck disable=SC2086
		$sudo install $owner -m 0644 "$tmp/$asset" "$stage/$asset" || die "No se pudo copiar $asset para actualizar."
		got=$(sha256 "$sudo" "$stage/$asset")
		got=${got%% *}
		[ "$got" = "$want" ] || die "El SHA-256 de $asset cambió antes de instalar. No se instala nada."
		printf '%s  %s\n' "$want" "$asset" >"$tmp/$sums.checked"
		# shellcheck disable=SC2086
		$sudo install $owner -m 0644 "$tmp/$sums.checked" "$stage/$sums" || die "No se pudo copiar $sums para actualizar."
		$sudo "$dir/aeat" update --from "$stage" --version "$version" --yes </dev/null ||
			die "sudo aeat update --from DIR --version $version --yes no instaló la release $version; mira su mensaje."
		return
	fi
	# sudo reads the password from the terminal, not from the pipe. A copy
	# next to the target, a second hash check on the root-owned copy, and a
	# rename close the swap window and replace a binary that is running.
	# $owner is two flags or nothing: it is split on purpose.
	if [ ! -d "$dir" ]; then
		# shellcheck disable=SC2086
		$sudo install -d $owner -m 0755 "$dir" || die "No se pudo crear $dir."
	fi
	staged_bin=$dir/.aeat.new
	# shellcheck disable=SC2086
	$sudo install $owner -m 0755 "$tmp/$asset" "$staged_bin" || die "No se pudo copiar aeat en $dir."
	got=$(sha256 "" "$staged_bin")
	got=${got%% *}
	if [ "$got" != "$want" ]; then
		die "El SHA-256 de $asset cambió antes de instalar. No se instala nada."
	fi
	$sudo mv -f "$staged_bin" "$dir/aeat" || die "No se pudo copiar aeat en $dir."
	staged_bin=
	echo "✓ Instalado en $dir/aeat"
	# The marker tells aeat update that this script installed the binary.
	# A folder of the tests gets none: aeat update changes only
	# /usr/local/bin/aeat.
	if [ -z "${AEAT_INSTALL_DIR:-}" ]; then
		printf '%s\n' install.sh >"$tmp/$marker"
		# shellcheck disable=SC2086
		{ $sudo install -d $owner -m 0755 "$lib_dir" &&
			$sudo install $owner -m 0644 "$tmp/$marker" "$lib_dir/$marker"; } ||
			die "No se pudo escribir $lib_dir/$marker."
	fi

	if [ "$(id -u)" = 0 ]; then
		echo "aeat $version (no se ejecuta como root para mostrar la versión)"
	else
		"$dir/aeat" --version
	fi

	echo
	# A unit file of the broker means that this machine is set up, whether
	# the broker runs or not. Setup wrote the units once: a new binary alone
	# keeps the old ones, and the broker keeps the old binary until a restart.
	if [ "$os" = darwin ]; then
		echo "Siguiente paso, según la máquina."
		echo
		echo "En el Mac que guarda el certificado, configura aeat:"
		echo "  sudo aeat setup --cert $cert_hint_mac"
		echo "Para una prueba contra el entorno de pruebas de la AEAT:"
		echo "  sudo aeat setup --cert $cert_hint_mac --env preproduction"
		next_on_client
	elif command -v systemctl >/dev/null 2>&1 && systemctl cat "$broker_unit" >/dev/null 2>&1; then
		echo "aeat ya está configurado en esta máquina. El broker sigue con el binario y las"
		echo "unidades de systemd anteriores hasta que ejecutes:"
		echo "  sudo aeat setup --update"
	else
		echo "Siguiente paso, según la máquina."
		echo
		echo "En la máquina que guarda el certificado, cópialo a la memoria y configura aeat:"
		echo "  cp tu-certificado.p12 /dev/shm/"
		echo "  sudo aeat setup --cert $cert_hint"
		echo "Para una prueba contra el entorno de pruebas de la AEAT:"
		echo "  sudo aeat setup --cert $cert_hint --env preproduction"
		next_on_client
	fi
	if [ -z "${AEAT_INSTALL_DIR:-}" ]; then
		echo
		echo "Las próximas versiones se instalan con:"
		echo "  sudo aeat update"
	fi
}

main "$@"
