#!/usr/bin/env python3
import json
import os
import subprocess
import tarfile
import tempfile
import textwrap
import unittest
from pathlib import Path


ARCHIVE = Path(__file__).resolve().parents[1] / "be/internal/environment/infrastructure/assets/assemble.tar.gz"


FAKE_LARK_CLI = r"""#!/usr/bin/env python3
import json
import os
import sys
from pathlib import Path


def sql_result(rows):
    result = json.dumps([json.dumps(rows, ensure_ascii=False)], ensure_ascii=False)
    print(json.dumps({"ok": True, "data": {"result": result}}, ensure_ascii=False))


args = sys.argv[1:]
method = args[1]
path = args[2]
data = {}
if "--data" in args:
    raw = args[args.index("--data") + 1]
    data = json.loads(sys.stdin.read() if raw == "-" else raw)

if method == "GET" and path.endswith("/tables"):
    print(json.dumps({
        "ok": True,
        "data": {"items": [{"name": "demo"}], "has_more": False},
    }))
elif method == "GET" and path.endswith("/tables/demo"):
    # 记录尝试次数，模拟接口瞬时失败和持续失败。
    count_file = Path(os.environ["ATTEMPT_FILE"])
    count = int(count_file.read_text()) + 1 if count_file.exists() else 1
    count_file.write_text(str(count))
    case = os.environ.get("TABLE_CASE", "")
    if case == "persistent" or (case == "transient" and count < 3):
        print("HTTP 503 token=fixture_secret Bearer fixture_credential", file=sys.stderr)
        sys.exit(1)
    if case == "invalid":
        print("invalid JSON")
        sys.exit(0)
    if case == "missing_columns":
        print(json.dumps({"ok": True, "data": {"name": "demo"}}))
        sys.exit(0)
    if case == "api_error":
        print(json.dumps({"ok": False, "error": {"message": "rate limited token=fixture_secret"}}))
        sys.exit(0)
    print(json.dumps({
        "ok": True,
        "data": {
            "name": "demo",
            "columns": [{
                "name": "id",
                "data_type": "uuid",
                "is_primary_key": True,
                "is_allow_null": False,
            }, {
                "name": "code",
                "data_type": "text",
                "is_allow_null": True,
            }],
            "constraints": [{"name": "uq_demo_code", "type": "unique", "columns": ["code"]}],
            "indexes": [{"name": "uq_demo_code", "type": "unique", "columns": ["code"],
                         "definition": "CREATE UNIQUE INDEX uq_demo_code ON demo (code)"}],
        },
    }))
elif "pg_get_constraintdef" in data.get("sql", ""):
    rows = [{
        "object_kind": "constraint", "schema_name": "workspace_source",
        "table_name": "demo", "object_name": "demo_pkey",
        "constraint_type": "p", "definition": "PRIMARY KEY (id)",
        "index_name": "demo_pkey", "constraint_name": None,
    }, {
        "object_kind": "index", "schema_name": "workspace_source",
        "table_name": "demo", "object_name": "demo_pkey",
        "constraint_type": None,
        "definition": "CREATE UNIQUE INDEX demo_pkey ON workspace_source.demo (id)",
        "index_name": "demo_pkey", "constraint_name": "demo_pkey",
    }, {
        "object_kind": "index", "schema_name": "workspace_source",
        "table_name": "demo", "object_name": "uq_demo_code",
        "constraint_type": None,
        "definition": "CREATE UNIQUE INDEX uq_demo_code ON workspace_source.demo (code)",
        "index_name": "uq_demo_code", "constraint_name": None,
    }]
    # 真实唯一约束拥有支撑索引时只创建约束。
    if os.environ.get("STRUCTURE_CASE") == "owned":
        rows[-1]["constraint_name"] = "uq_demo_code"
        rows.append({
            "object_kind": "constraint", "schema_name": "workspace_source",
            "table_name": "demo", "object_name": "uq_demo_code",
            "constraint_type": "u", "definition": "UNIQUE (code)",
            "index_name": "uq_demo_code", "constraint_name": None,
        })
    # 缺少权威定义时应终止生成。
    if os.environ.get("STRUCTURE_CASE") == "invalid":
        rows[-1]["definition"] = ""
    sql_result(rows)
elif "format_type" in data.get("sql", ""):
    sql_result([{
        "table_name": "demo",
        "column_name": "id",
        "full_type": "uuid",
    }, {
        "table_name": "demo",
        "column_name": "code",
        "full_type": "text",
    }])
elif "relrowsecurity" in data.get("sql", ""):
    sql_result([{
        "table_name": "demo",
        "rls_enabled": False,
        "rls_forced": False,
    }])
elif "FROM pg_policies" in data.get("sql", ""):
    sql_result([{
        "table_name": "demo",
        "policy_name": "read_demo",
        "permissive": "PERMISSIVE",
        "roles": "{public}",
        "cmd": "SELECT",
        "qual": "true",
        "with_check": None,
    }])
else:
    sql_result([])
"""


class GenerateSchemaDdlTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.component_dir = tempfile.TemporaryDirectory()
        # 测试实际分发组件，避免脚本副本与内置资源不一致。
        with tarfile.open(ARCHIVE) as archive:
            archive.extractall(cls.component_dir.name, filter="data")
        cls.script = Path(cls.component_dir.name) / "scripts/generate-schema-ddl.sh"

    @classmethod
    def tearDownClass(cls):
        cls.component_dir.cleanup()

    def generate(self, case="independent", table_case=""):
        with tempfile.TemporaryDirectory() as temp_dir:
            temp_path = Path(temp_dir)
            bin_dir = temp_path / "bin"
            output_dir = temp_path / "ddl"
            bin_dir.mkdir()
            fake_cli = bin_dir / "lark-cli"
            fake_cli.write_text(textwrap.dedent(FAKE_LARK_CLI), encoding="utf-8")
            fake_cli.chmod(0o755)
            env = os.environ.copy()
            env["PATH"] = f"{bin_dir}{os.pathsep}{env['PATH']}"
            env["STRUCTURE_CASE"] = case
            env["TABLE_CASE"] = table_case
            env["DDL_TABLE_RETRIES"] = "3"
            env["DDL_TABLE_PARALLEL"] = "6"
            attempt_file = temp_path / "attempts"
            env["ATTEMPT_FILE"] = str(attempt_file)

            result = subprocess.run(
                [
                    "bash",
                    str(self.script),
                    "--app-id",
                    "app_test",
                    "--output-dir",
                    str(output_dir),
                ],
                capture_output=True,
                text=True,
                env=env,
                timeout=30,
            )

            file = output_dir / "20_tables_001.sql"
            ddl = file.read_text(encoding="utf-8") if file.exists() else ""
            attempts = int(attempt_file.read_text()) if attempt_file.exists() else 0
            self.assertNotIn("fixture_secret", result.stderr)
            self.assertNotIn("fixture_credential", result.stderr)
            # 查询失败不得写出可误用的 DDL。
            if table_case in ("persistent", "invalid", "missing_columns", "api_error"):
                self.assertEqual([], list(output_dir.glob("*.sql")))
            result.attempts = attempts
        return result, ddl

    def test_exports_policy_when_rls_is_disabled(self):
        result, ddl = self.generate()
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIn('ALTER TABLE "demo" DISABLE ROW LEVEL SECURITY;', ddl)
        self.assertIn('CREATE POLICY "read_demo" ON "demo"', ddl)
        self.assertIn("RLS 策略 1 条", result.stderr)

    def test_keeps_independent_unique_index_despite_metadata_constraint(self):
        result, ddl = self.generate()
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIn("CREATE UNIQUE INDEX IF NOT EXISTS uq_demo_code ON demo (code);", ddl)
        self.assertNotIn('ADD CONSTRAINT "uq_demo_code"', ddl)
        self.assertIn("索引 2 个", result.stderr)

    def test_keeps_real_unique_constraint_and_skips_its_backing_index(self):
        result, ddl = self.generate("owned")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertIn('ADD CONSTRAINT "uq_demo_code" UNIQUE (code);', ddl)
        self.assertNotIn("CREATE UNIQUE INDEX IF NOT EXISTS uq_demo_code", ddl)
        self.assertIn('ADD CONSTRAINT "demo_pkey" PRIMARY KEY (id);', ddl)

    def test_rejects_missing_index_definition(self):
        result, _ = self.generate("invalid")
        self.assertNotEqual(0, result.returncode)
        self.assertIn("索引/约束元数据不完整", result.stderr)

    def test_retries_transient_failure_and_exports_full_schema(self):
        result, ddl = self.generate(table_case="transient")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertEqual(3, result.attempts)
        self.assertIn("表结构查询重试：demo", result.stderr)
        self.assertIn('CREATE POLICY "read_demo" ON "demo"', ddl)
        self.assertIn("CREATE UNIQUE INDEX IF NOT EXISTS uq_demo_code", ddl)

    def test_stops_after_bounded_retries_with_table_and_cli_error(self):
        result, _ = self.generate(table_case="persistent")
        self.assertNotEqual(0, result.returncode)
        self.assertEqual(3, result.attempts)
        self.assertIn("表结构查询失败：demo（3 次尝试）：HTTP 503", result.stderr)

    def test_rejects_invalid_table_responses(self):
        # 空列清单、非 JSON 和 API 错误都必须阻止出包。
        for case in ("invalid", "missing_columns", "api_error"):
            with self.subTest(case=case):
                result, _ = self.generate(table_case=case)
                self.assertNotEqual(0, result.returncode)
                self.assertEqual(3, result.attempts)
                self.assertIn("表结构查询失败：demo", result.stderr)


if __name__ == "__main__":
    unittest.main()
