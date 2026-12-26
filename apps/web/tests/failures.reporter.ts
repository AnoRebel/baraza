import { appendFileSync, mkdirSync } from "node:fs";
import { dirname } from "node:path";

import type { Reporter, TestCase, TestError, TestResult } from "@playwright/test/reporter";

/** What went wrong, in one line: a check that ran out of time says so first, and then what it waited for. */
function cause(errors: TestError[]) {
  return (
    errors
      .map(({ message }) => message ?? "")
      .join("\n")
      // eslint-disable-next-line no-control-regex -- the colours a terminal shows
      .replace(/\u001b\[[0-9;]*m/g, "")
      .split("\n")
      .map((line) => line.trim())
      .filter(Boolean)
      .slice(0, 4)
      .join(" | ")
      .slice(0, 300)
  );
}

/*
 * What failed, one line each, in the order it happened.
 *
 * The first failure is often the cause of the rest, and in the log of a whole
 * run it is thousands of lines above the end. Added to a file as well, so that
 * several runs can be read together once they are all done.
 */
export default class Failures implements Reporter {
  private lines: string[] = [];

  onTestEnd(test: TestCase, result: TestResult) {
    if (result.status === "skipped" || result.status === test.expectedStatus) return;
    const [, project, file, ...title] = test.titlePath();
    this.lines.push(
      `${result.startTime.toISOString().slice(11, 19)} [${project}] ${file}:${test.location.line} ${title.join(" > ")}\n         ${cause(result.errors) || result.status}`,
    );
  }

  /** Outside any check: a file that does not load, say, whose checks then never run. */
  onError(error: TestError) {
    const at = error.location ? `${error.location.file}:${error.location.line}` : "no file named";
    this.lines.push(
      `${new Date().toISOString().slice(11, 19)} [outside a check] ${at}\n         ${cause([error])}`,
    );
  }

  onEnd() {
    if (!this.lines.length) return;
    const list = this.lines.join("\n");
    process.stdout.write(`\n${this.lines.length} failed:\n${list}\n\n`);
    const into = process.env.BARAZA_TEST_FAILURES;
    if (!into) return;
    mkdirSync(dirname(into), { recursive: true });
    appendFileSync(into, `${list}\n`);
  }
}
