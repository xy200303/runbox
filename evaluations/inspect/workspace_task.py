"""Offline workspace verification task for Inspect AI on Runbox."""

from inspect_ai import Task, task
from inspect_ai.dataset import Sample
from inspect_ai.scorer import CORRECT, INCORRECT, Score, Scorer, Target, accuracy, scorer
from inspect_ai.solver import Generate, Solver, TaskState, solver
from inspect_ai.util import sandbox

SOLVE_PYTHON = (
    'a, b = map(int, open("input.txt", encoding="utf-8").read().split()); '
    'open("answer.txt", "w", encoding="utf-8").write(f"{a * b}\\n")'
)


@solver
def oracle() -> Solver:
    async def solve(state: TaskState, generate: Generate) -> TaskState:
        result = await sandbox().exec(["python3", "-c", SOLVE_PYTHON])
        if not result.success:
            raise RuntimeError(f"oracle command failed with exit {result.returncode}: {result.stdout}")
        state.output.completion = (await sandbox().read_file("answer.txt")).strip()
        return state

    return solve


@solver
def nop() -> Solver:
    async def solve(state: TaskState, generate: Generate) -> TaskState:
        return state

    return solve


@scorer(metrics=[accuracy()])
def workspace_scorer() -> Scorer:
    async def score(state: TaskState, target: Target) -> Score:
        try:
            answer = (await sandbox().read_file("answer.txt")).strip()
        except FileNotFoundError:
            return Score(value=INCORRECT, answer="")
        value = CORRECT if answer == target.text.strip() else INCORRECT
        return Score(value=value, answer=answer)

    return score


@task
def workspace(mode: str = "oracle") -> Task:
    if mode not in ("oracle", "nop"):
        raise ValueError("mode must be 'oracle' or 'nop'")
    return Task(
        dataset=[
            Sample(
                id="multiply",
                input="Read the two integers in `input.txt` and write their product to `answer.txt`.",
                target="42",
                files={"input.txt": "6 7\n"},
            )
        ],
        solver=oracle() if mode == "oracle" else nop(),
        scorer=workspace_scorer(),
        sandbox="runbox",
    )
