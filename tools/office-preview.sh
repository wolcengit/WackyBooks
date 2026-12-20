#!/bin/sh
# WackyBooks calls this helper with a private job directory and a file extension.
set -eu
work="$1"
format="$2"
case "$format" in doc|docx|rtf|xls|xlsx|ppt|pptx|odt|ods|odp) ;; *) exit 64 ;; esac
case "$work" in /*) ;; *) exit 64 ;; esac
[ -f "$work/source.$format" ]

# Limit the converter process tree and keep it away from the network and from
# the WackyBooks library, database, credentials and other temporary jobs.
ulimit -t 60
ulimit -f 131072
soffice="$(command -v libreoffice || command -v soffice)"
set -- --die-with-parent --new-session --unshare-all --clearenv   --ro-bind /usr /usr --ro-bind /bin /bin --ro-bind /lib /lib   --ro-bind-try /lib64 /lib64 --ro-bind-try /etc/fonts /etc/fonts   --ro-bind-try /etc/ld.so.cache /etc/ld.so.cache   --dev /dev --proc /proc --tmpfs /tmp --bind "$work" /work --chdir /work   --setenv HOME /work --setenv PATH /usr/bin:/bin --setenv LANG C.UTF-8   --setenv SAL_USE_VCLPLUGIN svp --setenv TMPDIR /tmp
exec bwrap "$@" -- "$soffice" -env:UserInstallation=file:///work/profile   --headless --nologo --nodefault --norestore   --convert-to pdf --outdir /work "/work/source.$format"
