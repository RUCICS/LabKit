#!/bin/sh
# 安装 LabKit 命令行工具（macOS、Linux、WSL）：
#
#   curl -fsSL __LABKIT_BASE_URL__/api/cli/install.sh | sh
#
# 从 LabKit 服务器下载适合本机的 labkit，按发布时的 SHA-256 校验，装到
# ~/.labkit/bin，并把这个目录加入你的登录 shell（bash、zsh、fish 或其他
# POSIX shell）的 PATH。可以重复运行：会换成服务器上的当前版本，不会重复
# 添加 PATH。labkit 自己的配置不动：服务器地址由材料包里的
# .labkit/config.toml 或第一次 labkit auth 记下。
#
# 环境变量：
#   LABKIT_INSTALL_DIR        安装目录，默认 ~/.labkit/bin
#   LABKIT_VERSION            安装指定版本，默认为服务器上的最新版本
#   LABKIT_NO_MODIFY_PATH=1   不修改 shell 的启动文件
set -eu

BASE_URL="${LABKIT_BASE_URL:-__LABKIT_BASE_URL__}"
INSTALL_DIR="${LABKIT_INSTALL_DIR:-$HOME/.labkit/bin}"
MARK="# Added by the LabKit installer"

say() { printf '%s\n' "$*"; }
fail() {
	printf 'labkit 安装失败：%s\n' "$*" >&2
	exit 1
}

fetch() { # fetch URL FILE
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 -o "$2" "$1" || fail "无法下载 $1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" || fail "无法下载 $1"
	else
		fail "需要 curl 或 wget"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | sed 's/.*= //'
	else
		fail "需要 sha256sum、shasum 或 openssl 之一来校验下载的文件"
	fi
}

# --- 平台 -----------------------------------------------------------------
case "$(uname -s)" in
Linux) os=linux ;;
Darwin) os=darwin ;;
MINGW* | MSYS* | CYGWIN*) fail "Windows 上请在 PowerShell 中运行：irm $BASE_URL/api/cli/install.ps1 | iex" ;;
*) fail "不支持的系统：$(uname -s)" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) fail "不支持的处理器架构：$(uname -m)" ;;
esac
# 在 Apple 芯片的 Mac 上，用 Rosetta 运行的终端会报告 x86_64；仍然安装原生版本。
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
	arch=arm64
fi

# --- 下载与校验 -----------------------------------------------------------
tmp=$(mktemp -d 2>/dev/null || mktemp -d -t labkit)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM

if [ -n "${LABKIT_VERSION:-}" ]; then
	version=$LABKIT_VERSION
else
	fetch "$BASE_URL/api/cli/latest" "$tmp/latest"
	version=$(tr -d ' \r\n' <"$tmp/latest")
fi
[ -n "$version" ] || fail "服务器没有提供可安装的版本"

asset="labkit_${version}_${os}_${arch}.tar.gz"
say "正在下载 labkit ${version}（$os/${arch}）……"
fetch "$BASE_URL/api/cli/dist/$version/$asset" "$tmp/$asset"
fetch "$BASE_URL/api/cli/dist/$version/checksums.txt" "$tmp/checksums.txt"
want=$(awk -v f="$asset" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$want" ] || fail "checksums.txt 中没有 $asset"
got=$(sha256_of "$tmp/$asset")
[ "$got" = "$want" ] || fail "$asset 的校验和不匹配（应为 ${want}，实际为 ${got}）"

tar -xzf "$tmp/$asset" -C "$tmp"
[ -f "$tmp/labkit-$os-$arch" ] || fail "安装包中没有 labkit-$os-$arch"
mkdir -p "$INSTALL_DIR"
# 先写到同目录的临时文件再改名，正在运行的 labkit 不会被写坏。
cp "$tmp/labkit-$os-$arch" "$INSTALL_DIR/.labkit.new"
chmod 755 "$INSTALL_DIR/.labkit.new"
mv -f "$INSTALL_DIR/.labkit.new" "$INSTALL_DIR/labkit"
say "已安装：$INSTALL_DIR/labkit"

# --- PATH -----------------------------------------------------------------
case "$INSTALL_DIR" in
"$HOME"/*) dir_expr="\$HOME${INSTALL_DIR#"$HOME"}" ;;
*) dir_expr=$INSTALL_DIR ;;
esac
posix_line="case \":\$PATH:\" in *\":$dir_expr:\"*) ;; *) export PATH=\"$dir_expr:\$PATH\" ;; esac"
fish_line="contains -- \"$dir_expr\" \$PATH; or set -gx PATH \"$dir_expr\" \$PATH"

changed=""
add_line() { # add_line FILE LINE
	if [ -f "$1" ] && grep -qF "$MARK" "$1"; then
		return 0
	fi
	mkdir -p "$(dirname "$1")"
	printf '\n%s\n%s\n' "$MARK" "$2" >>"$1"
	changed="$changed $1"
}

shell_name=$(basename "${SHELL:-sh}")
if [ "${LABKIT_NO_MODIFY_PATH:-}" != 1 ]; then
	case "$shell_name" in
	zsh)
		add_line "${ZDOTDIR:-$HOME}/.zshrc" "$posix_line"
		;;
	bash)
		# 交互式终端读 .bashrc；登录 shell（macOS 终端、ssh）读 .bash_profile，
		# 没有 .bash_profile 时读 .profile。
		add_line "$HOME/.bashrc" "$posix_line"
		if [ "$os" = darwin ] || [ -f "$HOME/.bash_profile" ]; then
			add_line "$HOME/.bash_profile" "$posix_line"
		else
			add_line "$HOME/.profile" "$posix_line"
		fi
		;;
	fish)
		add_line "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/labkit.fish" "$fish_line"
		;;
	*)
		add_line "$HOME/.profile" "$posix_line"
		;;
	esac
fi

say ""
case ":$PATH:" in
*":$INSTALL_DIR:"*)
	say "labkit 已经可以使用。"
	;;
*)
	if [ -n "$changed" ]; then
		say "已把 $INSTALL_DIR 加入 PATH：$changed"
		say "请打开一个新的终端，或者在当前终端执行："
	else
		say "请把 $INSTALL_DIR 加入 PATH，例如在当前终端执行："
	fi
	if [ "$shell_name" = fish ]; then
		say "  $fish_line"
	else
		say "  export PATH=\"$INSTALL_DIR:\$PATH\""
	fi
	;;
esac
say ""
say "下一步：在实验材料包的文件夹里运行 labkit auth，绑定你的账号（只需一次）。"
say "在材料包以外的目录绑定时，请写上服务器地址：labkit --server-url $BASE_URL auth"
