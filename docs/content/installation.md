---
title: Installation
weight: 1
---

# Installation

## Homebrew

```sh
brew install brunoribeiro127/tap/gobin
```

It includes the man pages and shell completions.

## Go

```sh
go install github.com/brunoribeiro127/gobin/cmd/gobin@latest
```

## Prebuilt binaries

Download the archive for your system from the
[latest release](https://github.com/brunoribeiro127/gobin/releases/latest) and
move `gobin` to a directory in your `PATH`.

On Windows, download the `.zip` and move `gobin.exe` to a directory in your
`PATH`, such as `%USERPROFILE%\go\bin`.

To check that the archive was built by the gobin repository, use the
[GitHub CLI](https://cli.github.com):

```sh
gh attestation verify <archive> --repo brunoribeiro127/gobin
```

## Source

It needs [Go](https://go.dev/doc/install) 1.27 or newer and
[Task](https://taskfile.dev/installation/):

```sh
git clone https://github.com/brunoribeiro127/gobin.git
cd gobin
task install
```

## Shell completion

Homebrew sets it up for you. Otherwise, `gobin completion <shell>` prints the
script for `bash`, `zsh`, `fish` or `powershell`. To see how to load it in your
shell, run `gobin completion <shell> --help`.

## Man pages

Homebrew installs them too. Otherwise, generate them in a directory where `man`
looks for pages. If `~/go/bin` is in your `PATH`:

```sh
gobin man ~/go/share/man/man1
```

Then read them with `man gobin` or `man gobin-install`. Generate them again after
upgrading gobin.
