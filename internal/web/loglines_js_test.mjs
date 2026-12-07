import fs from "node:fs";
import { isDeepStrictEqual } from "node:util";

const script = fs.readFileSync(new URL("static/loglines.js", import.meta.url), "utf8");
const { parseCommand, commandStream, compileRules, problemLevel } = new Function(
  script + "\nreturn { parseCommand, commandStream, compileRules, problemLevel };",
)();

function check(ok, what) {
  if (!ok) {
    console.error("loglines.js: FAILED: " + what);
    process.exit(1);
  }
}

const vectors = JSON.parse(fs.readFileSync(new URL("../workflow/testdata/commands.json", import.meta.url), "utf8"));
check(vectors.length > 0, "the shared vectors are read");
for (const v of vectors) {
  const next = commandStream();
  v.lines.forEach((line, i) => {
    const got = next(line);
    check(isDeepStrictEqual(got, v.want[i]), v.what + ": " + JSON.stringify(line) + " is " + JSON.stringify(got) + ", want " + JSON.stringify(v.want[i]));
  });
}
const bound = "::error::" + "x".repeat(64 * 1024 - 9);
check(parseCommand(bound) !== null, "a line of 64 KiB is a command");
check(parseCommand(bound + "x") === null, "a longer line is plain text, as on the server");
check(parseCommand("::error::\u00e9".padEnd(64 * 1024, "x")) === null, "the bound counts bytes, not letters");

const builtin = compileRules(null);
const level = (line, rules = builtin) => problemLevel(line, rules);
const table = {
  "TestParseError": null,
  "=== RUN   TestParseError": null,
  "--- PASS: TestParseError (0.00s)": null,
  "ok  \texample.com/app/errors\t0.012s": null,
  "errors.go:12: all good": null,
  "internal/errors.go": null,
  "0 errors, 0 warnings": null,
  "Retrying on error, retry 2 of 5": null,
  "on error, retry": null,
  "2026-11-20 10:00:00.123 xcodebuild[123:456] DVTAssertions: Warning in /Library/Xcode/Plug-ins/Foo.ideplugin: details": null,
  "DVTAssertions: Warning in /Applications/Xcode.app/Contents/SharedFrameworks/Foo.framework": null,
  "Test Case '-[AppTests testErrorMessage]' passed (0.001 seconds).": null,
  "go test --fail-fast ./...": null,
  "FAIL\texample.com/app\t0.5s": null,
  "    expected error message to be shown": null,
  "error": null,
  "errorCount=0": null,
  "main.c:12:5: error: expected ';' after expression": "error",
  "src/app.ts:3: warning: unused import": "warning",
  "lib/x.cc:7:1: fatal error: foo.h: No such file or directory": "error",
  "C:\\src\\main.c:12:5: error: expected": "error",
  "error: could not compile `app`": "error",
  "Error: Cannot find module 'x'": "error",
  "ERROR something broke": "error",
  "warning: unused variable": "warning",
  "WARN slow request": null,
  "WARNING: deprecated": "warning",
  "panic: runtime error: index out of range": "error",
  "fatal: not a git repository": "error",
  "[ERROR] Failed to execute goal": "error",
  "[WARNING] Using platform encoding": "warning",
  "  error: indented": "error",
  "2026-11-20T10:00:00Z ERROR db down": "error",
  "2026-11-20 10:00:00,123 WARN  com.example.Foo - slow": null,
  "2026-11-20 10:00:00,123 ERROR com.example.Foo - down": "error",
  "[2026-11-20T10:00:00.123+07:00] error: boom": "error",
  "10:00:00 warning: careful": "warning",
  "time=2026-11-20T10:00:00Z level=error msg=boom": "error",
  "time=2026-11-20T10:00:00Z level=WARN msg=slow": "warning",
  "lvl=crit msg=x": "error",
  'severity="warning" msg=x': "warning",
  "level=info msg=\"error in the message\"": null,
  "loglevel=error": null,
  '{"level":"error","msg":"boom"}': "error",
  '{"lvl":"warn","msg":"slow"}': "warning",
  '{"severity":"CRITICAL","message":"x"}': "error",
  '{"levelname":"WARNING","message":"x"}': "warning",
  '{"log.level":"error","message":"x"}': "error",
  '{"log":{"level":"warn"},"message":"x"}': "warning",
  '{"@l":"Fatal","@m":"x"}': "error",
  '{"level":50,"msg":"x"}': "error",
  '{"level":60,"msg":"x"}': "error",
  '{"level":40,"msg":"x"}': "warning",
  '{"level":30,"msg":"error in the message"}': null,
  '{"level":"info","msg":"error: in the message"}': null,
  '{"msg":"error: no level"}': null,
  '  {"level":"emergency"}': "error",
  '2026-11-20T10:00:00Z {"level":"alert"}': "error",
  '{"level":"error"': null,
  '[{"level":"error"}]': null,
  '{"level":"debug","msg":"x"} level=error': "error",
};
for (const [line, want] of Object.entries(table)) {
  check(level(line) === want, JSON.stringify(line) + " is " + level(line) + ", want " + want);
}

const xcode = [
  "Command line invocation:",
  "    /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild test -scheme Demo -destination platform=macOS",
  "2026-11-20 10:00:01.123 xcodebuild[4242:99001] [MT] DVTAssertions: Warning in /Library/Developer/Xcode/Sources/IDEFoundation/Foo.swift:123",
  "Details:  createItemModels creation requirements should not create capability item model for a capability item model that already exists.",
  "Function: createItemModels(for:itemModelSource:)",
  "Thread:   <_NSMainThread: 0x600001234567>{number = 1, name = main}",
  "Please file a bug at https://feedbackassistant.apple.com with this warning message and any useful information you can provide.",
  "CompileSwift normal arm64 /tmp/demo/Sources/Demo/ErrorView.swift (in target 'Demo' from project 'Demo')",
  "Test Suite 'ErrorHandlingTests' started at 2026-11-20 10:00:05.000.",
  "Test Case '-[DemoTests.ErrorHandlingTests testErrorMessageIsShown]' started.",
  "Test Case '-[DemoTests.ErrorHandlingTests testErrorMessageIsShown]' passed (0.004 seconds).",
  "Test Case '-[DemoTests.WarningTests testWarningBannerHides]' passed (0.002 seconds).",
  "Test Suite 'ErrorHandlingTests' passed at 2026-11-20 10:00:05.010.",
  "\t Executed 2 tests, with 0 failures (0 unexpected) in 0.006 (0.010) seconds",
  "** TEST SUCCEEDED **",
];
for (const line of xcode) {
  check(level(line) === null, "a green xcodebuild log marks no problem, but " + JSON.stringify(line) + " is " + level(line));
}

const go = compileRules({ match: ["^--- FAIL:", "^FAIL\\t"] });
check(level("--- FAIL: TestParse (0.00s)", go) === "error", "a match: pattern marks a line");
check(level("FAIL\texample.com/app\t0.5s", go) === "error", "each match: pattern marks a line");
check(level("error: still", go) === "error", "match: adds to the built-in rules");
const only = compileRules({ match: ["^--- FAIL:"], builtin: false });
check(level("error: not a word rule now", only) === null, "builtin: false drops the word rules");
check(level('{"level":"error"}', only) === null, "builtin: false drops the JSON rule");
check(level("level=error", only) === null, "builtin: false drops the logfmt rule");
check(level("--- FAIL: TestX", only) === "error", "builtin: false keeps match:");
const folded = compileRules({ match: ["(?i)^\\*\\* build failed \\*\\*"] });
check(level("** BUILD FAILED **", folded) === "error", "a leading (?i) folds case");
const examples = compileRules({ match: ["^--- FAIL:", "^FAIL\\t", "^panic: ", "^error\\[E\\d+\\]", "^ *FAIL ", "^FAILED ", "\\*\\* (BUILD|TEST) FAILED \\*\\*"], builtin: false });
for (const line of ["--- FAIL: TestX (0.01s)", "FAIL\texample.com/app\t0.5s", "panic: boom", "error[E0308]: mismatched types", " FAIL  src/app.test.ts", "FAILED tests/test_app.py::test_x - assert 1 == 2", "** BUILD FAILED **", "** TEST FAILED **"]) {
  check(level(line, examples) === "error", "the documented example marks " + JSON.stringify(line));
}
const broken = compileRules({ match: ["a(b", "^ok$"] });
check(broken.match.length === 1 && level("ok", broken) === "error", "a pattern the page cannot read is left out, the others kept");

console.log("loglines.js: ok");
