const COMMAND_MAX = 64 * 1024;
const commandBytes = new TextEncoder();

function unescapeCommand(text, value) {
  const codes = { "25": "%", "0D": "\r", "0A": "\n" };
  if (value) Object.assign(codes, { "3A": ":", "2C": "," });
  return text.replace(/%(25|0D|0A|3A|2C)/g, (all, code) => codes[code] || all);
}

function parseCommand(line) {
  if (!line.startsWith("::") || commandBytes.encode(line).length > COMMAND_MAX) return null;
  const rest = line.slice(2);
  const end = rest.indexOf("::");
  if (end < 0) return null;
  const head = rest.slice(0, end);
  const space = head.indexOf(" ");
  const name = space < 0 ? head : head.slice(0, space);
  const keys = space < 0 ? "" : head.slice(space + 1);
  if (name === "") return null;
  const props = [];
  if (keys !== "") {
    for (const pair of keys.split(",")) {
      const eq = pair.indexOf("=");
      if (eq <= 0) return null;
      props.push([pair.slice(0, eq), unescapeCommand(pair.slice(eq + 1), true)]);
    }
  }
  return { name, props: Object.fromEntries(props), message: unescapeCommand(rest.slice(end + 2), false) };
}

function commandStream() {
  let stop = "";
  return (line) => {
    if (stop !== "") {
      if (line === "::" + stop + "::") stop = "";
      return null;
    }
    const c = parseCommand(line);
    if (!c) return null;
    if (c.name === "stop-commands") {
      if (c.message === "") return null;
      stop = c.message;
    }
    return c;
  };
}

const ERROR_LEVELS = ["error", "err", "fatal", "critical", "crit", "panic", "alert", "emergency"];
const WARNING_LEVELS = ["warn", "warning"];

function levelOf(value) {
  if (typeof value === "number") return value >= 50 && value <= 60 ? "error" : value === 40 ? "warning" : null;
  if (typeof value !== "string") return null;
  const v = value.toLowerCase();
  if (ERROR_LEVELS.includes(v)) return "error";
  if (WARNING_LEVELS.includes(v)) return "warning";
  return null;
}

const STAMP = String.raw`(?:\[?\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?\]?\s+|\[?\d\d:\d\d:\d\d(?:[.,]\d+)?\]?\s+)?`;
const GNU = /^\s*(?:[A-Za-z]:)?[^\s:][^:]*:\d+(?::\d+)?:\s*(?:fatal )?(error|warning|fatal)(?: error)?:/i;
const LEADING = new RegExp(String.raw`^\s*` + STAMP + String.raw`\[?(error|warning|fatal|panic)[:\] ]`, "i");
const LOGFMT = /(?:^|\s)(?:level|lvl|severity)=("?)([A-Za-z]+)\1(?=\s|$)/i;
const JSON_START = new RegExp(String.raw`^\s*` + STAMP + String.raw`(\{.*\})\s*$`);

function jsonLevel(record) {
  const log = record.log;
  for (const v of [record.level, record.lvl, record.severity, record.levelname, record["log.level"], log && typeof log === "object" ? log.level : undefined, record["@l"]]) {
    if (v !== undefined) return levelOf(v);
  }
  return null;
}

function jsonRecord(plain) {
  const m = JSON_START.exec(plain);
  if (!m) return undefined;
  try {
    const record = JSON.parse(m[1]);
    return record && typeof record === "object" && !Array.isArray(record) ? record : undefined;
  } catch {
    return undefined;
  }
}

function builtinLevel(plain) {
  const record = jsonRecord(plain);
  if (record) return jsonLevel(record);
  const gnu = GNU.exec(plain);
  if (gnu) return gnu[1].toLowerCase() === "warning" ? "warning" : "error";
  const lead = LEADING.exec(plain);
  if (lead) return lead[1].toLowerCase() === "warning" ? "warning" : "error";
  const pair = LOGFMT.exec(plain);
  return pair ? levelOf(pair[2]) : null;
}

function compileRules(spec) {
  const rules = { builtin: !spec || spec.builtin !== false, match: [] };
  for (const pattern of (spec && spec.match) || []) {
    const folded = pattern.startsWith("(?i)");
    try {
      rules.match.push(new RegExp(folded ? pattern.slice(4) : pattern, folded ? "iu" : "u"));
    } catch {
    }
  }
  return rules;
}

function problemLevel(plain, rules) {
  if (rules.match.some((re) => re.test(plain))) return "error";
  return rules.builtin ? builtinLevel(plain) : null;
}
