"""Fail the cumulative macOS gate if native proof was absent or partial."""
import json
from pathlib import Path
import sys


STAGES = [
    "exact_offline_home_observed",
    "explicit_private_initialization",
    "created_one_session_read_revision_zero",
    "draft_observed_without_presave_write",
    "exact_mock_pair_committed_and_read",
    "dirty_draft_keep_editing_preserved",
    "discard_returned_home_without_commit",
    "fresh_process_reached_offline_home",
    "fresh_process_opened_existing_private_state",
    "fresh_process_reopened_same_turn",
    "fresh_editor_has_no_dirty_draft",
]


def verify(report):
    status = report.get("status")
    if status != "COMPLETE":
        if status not in ("NOT_RUN", "FAILED", "PARTIAL"):
            status = "UNRECOGNIZED"
        raise ValueError(f"required stock macOS Accessibility exercise did not complete ({status})")
    if (report.get("window") is not True or report.get("offlineHome") is not True
            or report.get("controls") != ["Sessions", "Workspace", "Reviews"]
            or report.get("stages") != STAGES
            or report.get("verifiedRevisions") != [0, 0, 1, 1, 1]):
        raise ValueError("macOS native report is missing required proof markers")


if __name__ == "__main__":
    try:
        with Path(sys.argv[1]).open(encoding="utf-8") as stream:
            report = json.load(stream)
        if not isinstance(report, dict):
            raise ValueError("invalid macOS native report")
        verify(report)
    except (IndexError, OSError, json.JSONDecodeError):
        raise SystemExit("required macOS native proof report was not readable")
    except ValueError as err:
        raise SystemExit(str(err))
    print("macOS native session proof complete: revisions 0, 0, 1, 1, 1")
