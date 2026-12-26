#!/usr/bin/env bash
set -euo pipefail

# ask-helper-questions.sh — send test questions to the Ask helper API and
# write a Markdown table of results. A person judges the expected points.
#
# Usage:
#   hack/ask-helper-questions.sh --base-url http://localhost:8080 \
#     --cookie <session-cookie> \
#     --questions docs/release-testing/ask-helper-questions.md
#
# The script reads questions from the Markdown file, sends each one through
# POST /api/helper/questions, polls for the answer, and writes a table to
# stdout. It does not print credentials or secret values.

BASE_URL=""
COOKIE=""
QUESTIONS_FILE=""
OUTPUT_FILE=""
POLL_INTERVAL=2
POLL_TIMEOUT=70

usage() {
    cat <<'EOF'
Usage: hack/ask-helper-questions.sh --base-url URL --cookie COOKIE --questions FILE [--output FILE]

Options:
  --base-url URL    AgentHive API base URL (required)
  --cookie COOKIE   Session cookie string (required)
  --questions FILE  Path to the questions Markdown file (required)
  --output FILE     Write results to this file instead of stdout
  --poll-interval N Seconds between polls (default: 2)
  --poll-timeout N  Max seconds to wait for an answer (default: 70)
EOF
    exit 1
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --base-url)   BASE_URL="$2"; shift 2 ;;
        --cookie)     COOKIE="$2"; shift 2 ;;
        --questions)  QUESTIONS_FILE="$2"; shift 2 ;;
        --output)     OUTPUT_FILE="$2"; shift 2 ;;
        --poll-interval) POLL_INTERVAL="$2"; shift 2 ;;
        --poll-timeout) POLL_TIMEOUT="$2"; shift 2 ;;
        *)            usage ;;
    esac
done

if [[ -z "$BASE_URL" || -z "$COOKIE" || -z "$QUESTIONS_FILE" ]]; then
    usage
fi

if [[ ! -f "$QUESTIONS_FILE" ]]; then
    echo "Questions file not found: $QUESTIONS_FILE" >&2
    exit 1
fi

# Parse questions from the Markdown file.
# Each question block has:
#   ### Qn: <question text>
#   **Context:** <context JSON-like description>
#   **Expected points:**
#   1. <point>
#   2. <point>
#
# We extract: question text, context fields, and expected points.

declare -a Q_TEXTS=()
declare -a Q_PLACES=()
declare -a Q_FIELDS=()
declare -a Q_EXPECTED=()
declare -a Q_DOCS_PAGES=()

current_question=""
current_place=""
current_fields=""
current_docs_page=""
in_expected=false
expected_points=""
q_index=0

while IFS= read -r line; do
    # Detect question heading
    if [[ "$line" =~ ^###\ Q[0-9]+:\ (.*) ]]; then
        # Save previous question if any
        if [[ -n "$current_question" ]]; then
            Q_TEXTS+=("$current_question")
            Q_PLACES+=("$current_place")
            Q_FIELDS+=("$current_fields")
            Q_EXPECTED+=("$expected_points")
            Q_DOCS_PAGES+=("$current_docs_page")
            q_index=$((q_index + 1))
        fi
        current_question="${BASH_REMATCH[1]}"
        current_place=""
        current_fields=""
        current_docs_page=""
        in_expected=false
        expected_points=""
        continue
    fi

    # Detect section heading (non-question)
    if [[ "$line" =~ ^##\  ]] && [[ ! "$line" =~ ^###\ Q ]]; then
        # Extract place from section heading for context
        continue
    fi

    # Detect Context line
    if [[ "$line" =~ \*\*Context:\*\*\ (.*) ]]; then
        current_fields="${BASH_REMATCH[1]}"
        continue
    fi

    # Detect Expected points header
    if [[ "$line" =~ \*\*Expected\ points:\*\* ]]; then
        in_expected=true
        continue
    fi

    # Collect expected points
    if $in_expected; then
        if [[ "$line" =~ ^[0-9]+\.\ (.*) ]]; then
            if [[ -n "$expected_points" ]]; then
                expected_points="$expected_points | ${BASH_REMATCH[1]}"
            else
                expected_points="${BASH_REMATCH[1]}"
            fi
        elif [[ -n "$line" && ! "$line" =~ ^[0-9]+\.\  ]]; then
            in_expected=false
        fi
        continue
    fi
done < "$QUESTIONS_FILE"

# Save last question
if [[ -n "$current_question" ]]; then
    Q_TEXTS+=("$current_question")
    Q_PLACES+=("$current_place")
    Q_FIELDS+=("$current_fields")
    Q_EXPECTED+=("$expected_points")
    Q_DOCS_PAGES+=("$current_docs_page")
fi

total=${#Q_TEXTS[@]}
if [[ $total -eq 0 ]]; then
    echo "No questions found in $QUESTIONS_FILE" >&2
    exit 1
fi

# Build context fields JSON from the context description.
# The context line has format: key: "value", key: "value", ...
build_context_json() {
    local context_desc="$1"
    local place_id="$2"
    local fields_json="["
    local first=true

    # Parse key: "value" pairs
    while [[ "$context_desc" =~ ([a-zA-Z0-9_-]+):\ *\"([^\"]*)\" ]]; do
        local key="${BASH_REMATCH[1]}"
        local value="${BASH_REMATCH[2]}"
        if $first; then
            first=false
        else
            fields_json+=","
        fi
        fields_json+="{\"label\":\"$key\",\"value\":\"$value\"}"
        context_desc="${context_desc#*"${BASH_REMATCH[0]}"}"
    done
    fields_json+="]"
    echo "$fields_json"
}

# Determine docsPage from context fields
get_docs_page() {
    local context_desc="${1//\`/}"
    # Default docs page based on common patterns
    if [[ "$context_desc" =~ recipeName ]] && [[ "$context_desc" =~ error: ]]; then
        echo "/docs/admin/images/"
    elif [[ "$context_desc" =~ recipeName ]]; then
        echo "/docs/admin/images/"
    elif [[ "$context_desc" =~ tab:.*Capabilities ]] && [[ "$context_desc" =~ name: ]]; then
        echo "/docs/admin/harness-page/#capability-detail"
    elif [[ "$context_desc" =~ tab:.*Capabilities ]]; then
        echo "/docs/admin/harness-page/"
    elif [[ "$context_desc" =~ kind:.*Env ]] || [[ "$context_desc" =~ kind:.*SSH ]] || [[ "$context_desc" =~ kind:.*File ]] || [[ "$context_desc" =~ kind:.*Registry ]]; then
        echo "/docs/use/credentials/#credentials"
    elif [[ "$context_desc" =~ ingressMode ]] || [[ "$context_desc" =~ egressMode ]]; then
        echo "/docs/admin/network/"
    elif [[ "$context_desc" =~ presetName ]] || [[ "$context_desc" =~ attachMode ]]; then
        echo "/docs/admin/network/#writing-rules"
    elif [[ "$context_desc" =~ agentType.*phase.*Failed ]] || [[ "$context_desc" =~ failedStep ]]; then
        echo "/docs/reference/troubleshooting/"
    elif [[ "$context_desc" =~ modelReach ]] || [[ "$context_desc" =~ cpuMemory ]] || [[ "$context_desc" =~ runtimeClass ]]; then
        echo "/docs/use/create-agent/#step-1-agent"
    elif [[ "$context_desc" =~ enabledCapabilities ]]; then
        echo "/docs/use/create-agent/#step-3-capabilities"
    elif [[ "$context_desc" =~ sshKeyAttached ]] || [[ "$context_desc" =~ envEntryCount ]]; then
        echo "/docs/use/create-agent/#step-5-credentials"
    else
        echo "/docs/use/ask-helper/"
    fi
}

# Determine place ID from context
get_place_id() {
    local context_desc="$1"
    # Strip backticks for cleaner matching
    context_desc="${context_desc//\`/}"
    if [[ "$context_desc" =~ recipeName ]] && [[ "$context_desc" =~ error: ]]; then
        echo "images/failed-build"
    elif [[ "$context_desc" =~ recipeName ]]; then
        echo "images/recipe-editor"
    elif [[ "$context_desc" =~ tab:.*Capabilities ]] && [[ "$context_desc" =~ name: ]]; then
        echo "harness/capability"
    elif [[ "$context_desc" =~ tab:.*Capabilities ]]; then
        echo "harness/list"
    elif [[ "$context_desc" =~ kind: ]]; then
        echo "credentials/form"
    elif [[ "$context_desc" =~ presetName ]]; then
        echo "network/preset-editor"
    elif [[ "$context_desc" =~ ingressMode ]]; then
        echo "network/page"
    elif [[ "$context_desc" =~ failedStep ]] || [[ "$context_desc" =~ phase.*Failed ]]; then
        echo "agent/failed"
    elif [[ "$context_desc" =~ modelReach ]] || [[ "$context_desc" =~ cpuMemory ]]; then
        echo "new-agent/agent"
    elif [[ "$context_desc" =~ enabledCapabilities ]]; then
        echo "new-agent/capabilities"
    elif [[ "$context_desc" =~ sshKeyAttached ]]; then
        echo "new-agent/credentials"
    else
        echo "harness/list"
    fi
}

# Start output
output() {
    if [[ -n "$OUTPUT_FILE" ]]; then
        tee "$OUTPUT_FILE"
    else
        cat
    fi
}

{
    echo "# Ask helper test results"
    echo ""
    echo "| # | Place | Question | Time (s) | Expected points | Answer |"
    echo "|---|---|---|---|---|---|"
} | output

for i in $(seq 0 $((total - 1))); do
    question="${Q_TEXTS[$i]}"
    place_id=$(get_place_id "${Q_FIELDS[$i]}")
    docs_page=$(get_docs_page "${Q_FIELDS[$i]}")
    fields_json=$(build_context_json "${Q_FIELDS[$i]}" "$place_id")
    expected="${Q_EXPECTED[$i]}"

    # Send question
    start_time=$(date +%s)
    response=$(curl -s -w "\n%{http_code}" \
        -X POST \
        -H "Content-Type: application/json" \
        -H "Cookie: $COOKIE" \
        -d "{
            \"place\": \"$place_id\",
            \"docsPage\": \"$docs_page\",
            \"fields\": $fields_json,
            \"question\": $(echo "$question" | python3 -c 'import sys,json; print(json.dumps(sys.stdin.read().strip()))')
        }" \
        "$BASE_URL/api/helper/questions" 2>/dev/null) || true

    http_code=$(echo "$response" | tail -1)
    body=$(echo "$response" | sed '$d')

    if [[ "$http_code" != "202" ]]; then
        end_time=$(date +%s)
        elapsed=$((end_time - start_time))
        echo "| $((i + 1)) | $place_id | $question | $elapsed | $expected | **Failed to send:** HTTP $http_code |" | output
        continue
    fi

    question_id=$(echo "$body" | python3 -c 'import sys,json; print(json.loads(sys.stdin.read())["id"])' 2>/dev/null) || true

    if [[ -z "$question_id" ]]; then
        end_time=$(date +%s)
        elapsed=$((end_time - start_time))
        echo "| $((i + 1)) | $place_id | $question | $elapsed | $expected | **Failed to get question ID** |" | output
        continue
    fi

    # Poll for answer
    answer=""
    status=""
    for attempt in $(seq 1 $((POLL_TIMEOUT / POLL_INTERVAL))); do
        sleep "$POLL_INTERVAL"
        poll_response=$(curl -s -w "\n%{http_code}" \
            -H "Cookie: $COOKIE" \
            "$BASE_URL/api/helper/questions/$question_id?wait=5" 2>/dev/null) || true

        poll_code=$(echo "$poll_response" | tail -1)
        poll_body=$(echo "$poll_response" | sed '$d')

        status=$(echo "$poll_body" | python3 -c 'import sys,json; print(json.loads(sys.stdin.read()).get("status",""))' 2>/dev/null) || true
        answer=$(echo "$poll_body" | python3 -c 'import sys,json; print(json.loads(sys.stdin.read()).get("answer",""))' 2>/dev/null) || true

        if [[ "$status" == "Succeeded" || "$status" == "Failed" || "$status" == "Cancelled" ]]; then
            break
        fi
    done

    end_time=$(date +%s)
    elapsed=$((end_time - start_time))

    # Check expected points
    points_found=""
    points_missing=""
    IFS='|' read -ra POINTS <<< "$expected"
    for point in "${POINTS[@]}"; do
        point=$(echo "$point" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
        if [[ -z "$point" ]]; then continue; fi
        # Check if key words from the point appear in the answer
        # Use first 3 significant words as the check
        keywords=$(echo "$point" | python3 -c '
import sys, re
text = sys.stdin.read().strip()
# Remove common stop words
words = re.findall(r"\b[a-zA-Z]{3,}\b", text.lower())
stop = {"the","and","that","this","what","how","does","with","for","are","not","can","may","its","has","have","been","will","from","into","also","then","than","than","when","where","which","your","they","them","their","there","about","after","before","between","through","during","without","within","each","every","both","few","more","most","other","some","such","no","nor","only","own","same","so","than","too","very","just","because","but","if","or","in","on","to","of","at","by"}
significant = [w for w in words if w not in stop][:3]
print(" ".join(significant))
' 2>/dev/null) || keywords=""

        if [[ -n "$keywords" ]]; then
            all_found=true
            for kw in $keywords; do
                if ! echo "$answer" | grep -qi "$kw"; then
                    all_found=false
                    break
                fi
            done
            if $all_found && [[ -n "$keywords" ]]; then
                points_found+="FOUND: $point; "
            else
                points_missing+="MISSING: $point; "
            fi
        else
            points_missing+="MISSING: $point; "
        fi
    done

    # Truncate answer for the table
    short_answer=$(echo "$answer" | head -c 200)
    if [[ ${#answer} -gt 200 ]]; then
        short_answer="$short_answer…"
    fi
    # Escape pipe characters in answer
    short_answer=$(echo "$short_answer" | sed 's/|/\\|/g')
    points_summary="${points_found}${points_missing}"

    echo "| $((i + 1)) | $place_id | $question | $elapsed | $points_summary | $status: $short_answer |" | output
done

{
    echo ""
    echo "**Run complete.** A person should review each row and judge whether the"
    echo "answer actually contains the expected points (the script only checks"
    echo "for keyword matches)."
} | output
