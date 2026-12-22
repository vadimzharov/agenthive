package instances

// taskHandoffWatcherScript is POSIX sh and BusyBox-compatible. Arguments are
// CLI process-group ID, handoff path, maximum bytes, output path, idle seconds,
// deadline epoch seconds, marker path, polling seconds, and TERM grace seconds.
// It accepts the parser's minimum submission shape: a non-empty, non-NUL file
// within the configured byte limit. ParseTaskHandoff performs the full UTF-8
// and optional YAML front-matter validation when the run is finalized.
const taskHandoffWatcherScript = `
pgid=$1 handoff=$2 max_bytes=$3 output=$4 idle=$5 deadline=$6 marker=$7 poll=$8 grace=$9 done_file=${10}
last_size=0
[ -f "$output" ] && last_size=$(wc -c < "$output" | tr -d ' ')
last_change=$(date +%s)
while :; do
  [ ! -f "$done_file" ] || exit 0
  if ! kill -0 "-$pgid" 2>/dev/null; then exit 0; fi
  size=0
  [ -f "$output" ] && size=$(wc -c < "$output" | tr -d ' ')
  now=$(date +%s)
  if [ "$size" != "$last_size" ]; then last_size=$size; last_change=$now; fi
  valid=0
  if [ -s "$handoff" ]; then
    handoff_size=$(wc -c < "$handoff" | tr -d ' ')
    clean_size=$(LC_ALL=C tr -d '\000' < "$handoff" | wc -c | tr -d ' ')
    if [ "$handoff_size" -gt 0 ] && [ "$handoff_size" -le "$max_bytes" ] && [ "$clean_size" -eq "$handoff_size" ]; then valid=1; fi
  fi
  near_deadline=0
  [ "$deadline" -gt 0 ] && [ "$now" -gt "$((deadline - 30))" ] && near_deadline=1
  if [ "$valid" -eq 1 ] && { [ "$((now - last_change))" -ge "$idle" ] || [ "$near_deadline" -eq 1 ]; }; then
    printf '%s\n' handoff > "$marker"
    kill -TERM "-$pgid" 2>/dev/null || :
    sleep "$grace"
    kill -KILL "-$pgid" 2>/dev/null || :
    exit 0
  fi
  sleep "$poll"
done
`
