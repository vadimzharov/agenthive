# Keep this script POSIX sh: it runs in the source image, which may be a
# user-built toolbox. Shipped images have GNU tar as "gtar" for its checkpoint
# hook; without gtar or sync -f, this is the plain tar stream.
# Always unpack with the image's own tar: GNU tar fails as UID 1000 when it
# can't set the mode and time of the root-owned target folder.
COPY_STEP_MIB=32
COPY_STEP_RECORDS=$((COPY_STEP_MIB * 1024 * 1024 / (20 * 512)))

copy_tree() {
  source="$1"
  target="$2"
  shift 2
  if command -v gtar >/dev/null 2>&1 && sync -f "$target" 2>/dev/null; then
    gtar -C "$source" "$@" --blocking-factor=20 --checkpoint="$COPY_STEP_RECORDS" \
      --checkpoint-action="exec=sync -f $target" -cf - . \
      | tar -C "$target" -xf -
  else
    tar -C "$source" "$@" -cf - . | tar -C "$target" -xf -
  fi
}
