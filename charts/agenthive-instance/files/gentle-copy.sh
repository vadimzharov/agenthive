# Keep this script POSIX sh: it runs in the source image, which may be a
# user-built toolbox. GNU tar's checkpoint hook is optional; BusyBox tar and
# images without sync -f fall back to the original tar stream.
COPY_STEP_MIB=32
COPY_STEP_RECORDS=$((COPY_STEP_MIB * 1024 * 1024 / (20 * 512)))

copy_tree() {
  source="$1"
  target="$2"
  shift 2
  if tar --help 2>&1 | grep -q -- '--checkpoint-action' && sync -f "$target" 2>/dev/null; then
    tar -C "$source" "$@" --blocking-factor=20 --checkpoint="$COPY_STEP_RECORDS" \
      --checkpoint-action="exec=sync -f $target" -cf - . \
      | tar -C "$target" -xf -
  else
    tar -C "$source" "$@" -cf - . | tar -C "$target" -xf -
  fi
}
