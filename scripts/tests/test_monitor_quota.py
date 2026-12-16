import importlib.util
import unittest
from pathlib import Path
from unittest.mock import patch


def module(name):
    spec = importlib.util.spec_from_file_location(
        name, Path(__file__).resolve().parents[1] / "ops" / (name + ".py")
    )
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


q = module("monitor-quota")
report = module("resource-report")


class LimitTest(unittest.TestCase):
    def setUp(self):
        self.plan = [
            {
                "service": service,
                "id": hex(i + 1)[2:] * 64,
                "started": "start",
                "nano": False,
                "value": -1,
                "target": target,
            }
            for i, (service, target) in enumerate(q.TARGETS.items())
        ]
        self.plan[-1].update(nano=True, value=10000)
        self.live = {row["service"]: row.copy() for row in self.plan}

    def test_rollback_on_partial_failure(self):
        def write(row, target):
            self.live[row["service"]]["value"] = target
            if row == self.plan[2] and target == row["target"]:
                raise RuntimeError("interrupted")

        with (
            patch.object(q, "read", side_effect=self.live.__getitem__),
            patch.object(q, "update", side_effect=write),
            self.assertRaisesRegex(RuntimeError, "interrupted"),
        ):
            q.apply(self.plan)
        self.assertEqual(self.plan, list(self.live.values()))

    def test_refuse_a_replacement_or_wrong_project(self):
        with (
            patch.object(q, "read", side_effect=self.live.__getitem__),
            patch.object(q, "docker") as docker,
        ):
            self.live["promtail"]["started"] = "new"
            with self.assertRaises(RuntimeError):
                q.apply(self.plan)
            self.plan[0]["service"] = "postgres"
            with self.assertRaises(RuntimeError):
                q.apply(self.plan)
            docker.assert_not_called()

    def test_unlimited_never_uses_zero_nano(self):
        with (
            patch.object(q, "check", return_value=-1),
            patch.object(q, "docker") as docker,
        ):
            q.update(self.plan[0], -1)
            docker.assert_called_once_with(
                "update", "--cpu-period", "100000", "--cpu-quota", "-1", "1" * 64
            )
        self.assertEqual(
            q.quota({"NanoCpus": 0, "CpuPeriod": 100000, "CpuQuota": -1}), -1
        )
        self.assertEqual(
            q.quota({"NanoCpus": 250000000, "CpuPeriod": 0, "CpuQuota": 0}), 25000
        )

    def test_core_cpu_grouped_without_other_containers(self):
        paths = {
            "a": ("gak_ai", None),
            "b": ("gak_ai", None),
            "c": ("other_containers", None),
        }
        totals = report.summary(
            paths,
            [
                (10, {k: (0, 0, 0, 0) for k in paths}),
                (
                    12,
                    {
                        "a": (1000000, 0, 0, 0),
                        "b": (500000, 1, 0, 0),
                        "c": (2000000, 0, 0, 0),
                    },
                ),
            ],
        )
        self.assertEqual(totals["project_total"]["cpu_mean_pct"], 75)
        self.assertEqual(totals["other_containers"]["cpu_mean_pct"], 100)
        self.assertEqual(totals["gak_ai"]["throttled_intervals"], 1)
