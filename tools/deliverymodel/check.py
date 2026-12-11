"""Run finite delivery models offline, including expected counterexamples."""

from pathlib import Path
import os
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
JAR = Path(os.environ["TLA_JAR"]).resolve()
JAVA = os.environ.get("JAVA", "java")


def check(name, module, constants, invariants, counterexample=None):
    """Report a pass only when TLC finished or found exactly the named fault."""
    config = ["INIT Init", "NEXT Next", "CONSTANTS"]
    config.extend(f"  {key} = {str(value).upper()}" for key, value in constants.items())
    config.extend(f"INVARIANT {key}" for key in invariants.split())
    with tempfile.TemporaryDirectory() as work:
        source = f"{module}.tla"
        shutil.copy(ROOT / source, work)
        Path(work, "Check.cfg").write_text("\n".join(config) + "\n", encoding="utf-8")
        result = subprocess.run(
            [JAVA, "-Xmx384m", "-XX:+UseParallelGC", "-cp", str(JAR), "tlc2.TLC",
             "-workers", "1", "-fp", "0", "-seed", "123", "-config", "Check.cfg", source],
            cwd=work, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            check=False,
        )
    output = result.stdout
    states = re.search(r"([\d,]+) distinct states found", output)
    if counterexample:
        correct = (result.returncode != 0 and "State 1:" in output
                   and f"Invariant {counterexample} is violated" in output)
    else:
        correct = result.returncode == 0 and "No error has been found" in output
    if not correct or not states:
        raise SystemExit(f"{name} failed\n{output}")
    print(name, states[1], "states", "expected counterexample" if counterexample else "pass",
          counterexample or invariants, flush=True)
    if counterexample:
        print(" -> ".join(re.findall(r"^State \d+: <([^ >]+)", output, re.MULTILINE)))


if __name__ == "__main__":
    queue = dict(ReserveFirst=True, RetryMissing=False, MaxReminders=3)
    check("reserve", "Queue", queue, "NoReplay NoSilentLoss NoReopenedAck Evidence")
    check("old-queue", "Queue", dict(queue, ReserveFirst=False), "NoReplay", "NoReplay")
    check("guess", "Queue", dict(queue, RetryMissing=True), "NoReplay", "NoReplay")
    window = dict(ReserveFirst=True, Limit=256, NewLines=256)
    check("reserved-id", "Identity", window, "NoMisack NoReuse Bounded")
    check("old-id", "Identity", dict(window, ReserveFirst=False), "NoMisack", "NoMisack")
    check("eviction", "Identity", window, "AllUnackedRetained", "AllUnackedRetained")
