# Makefile 目标/依赖解析（共用源；批次五百四十八）。
#
# 被 scripts/check-ci-modes.sh 与 scripts/check-ci-gate-parity.sh 共用——解析口径只此
# 一份：两处各写一份 awk = 两个真相源 = 必然漂（与「清单被掏空」同一族的静默失效）。
#
# 依赖解析规则（Make 语义）：目标行以反斜杠续行时，后续 TAB 缩进行是**依赖**；目标行
# 不带反斜杠时，后续 TAB 缩而行是**配方**（不是依赖）。两者必须分开，否则「把
# fmt-check 的 gofmt 命令当成它的依赖」会让判据面整个错位。
#
# 依赖：调用方先设 MAKEFILE（默认 Makefile），再 source 本文件。
#
# 提供：
#   makefile_targets_raw          —— "name<TAB>deps" 每行一个目标（deps 为空格分隔）
#   makefile_target_exists <name>  —— 目标存在则返回 0
#   makefile_target_deps <name>    —— 依赖集（去重排序，空格分隔；无依赖则空串）
#   makefile_closure_targets <name> —— 目标的**传递闭包**（展开依赖，去重排序）

makefile_targets_raw() {
  awk '
    function flush() { if (cur != "") { print cur "\t" deps; cur = ""; deps = "" } }
    /^[a-zA-Z0-9][a-zA-Z0-9_.-]*:/ {
      flush();
      line = $0; sub(/#.*$/, "", line);
      name = line; sub(/:.*$/, "", name);
      rest = line; sub(/^[a-zA-Z0-9][a-zA-Z0-9_.-]*:[ \t]*/, "", rest);
      cur = name; deps = rest;
      pending = (rest ~ /[ \t]*\\[ \t]*$/);
      next
    }
    pending == 1 && /^[ \t]/ {
      line = $0; sub(/#.*$/, "", line); sub(/^[ \t]+/, "", line);
      deps = deps " " line;
      pending = (line ~ /[ \t]*\\[ \t]*$/);
      next
    }
    { flush(); pending = 0 }
    END { flush() }
  ' "${MAKEFILE:-Makefile}"
}

makefile_target_exists() {
  printf '%s\n' "$(makefile_targets_raw)" | awk -F'\t' -v t="$1" '$1 == t { found = 1 } END { exit(found ? 0 : 1) }'
}

makefile_target_deps() {
  printf '%s\n' "$(makefile_targets_raw)" | awk -F'\t' -v t="$1" '
    $1 == t { print $2; found = 1 }
    END { if (!found) exit 1 }
  ' | tr '\\' ' ' | tr ' \t' '\n\n' | grep -vE '^$' | sort -u
}

# makefile_closure_targets 目标的传递闭包（不含目标自身）：门禁面展开成门禁集用。
makefile_closure_targets() {
  local root="$1" seen="" frontier="$1" depth=0 next=""
  while [ -n "$frontier" ] && [ "$depth" -lt 8 ]; do
    next=""
    for t in $frontier; do
      for d in $(makefile_target_deps "$t"); do
        case " $seen $root " in *" $d "*) continue ;; esac
        seen="$seen $d"
        next="$next $d"
      done
    done
    frontier="$next"
    depth=$((depth + 1))
  done
  printf '%s\n' $seen | sort -u
}
