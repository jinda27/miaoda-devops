import json
import os
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path


ARCHIVE = Path(__file__).resolve().parents[1] / "be/internal/environment/infrastructure/assets/assemble.tar.gz"


class WebhookExportTest(unittest.TestCase):
    def generate(self, values):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            # 使用实际分发脚本，CLI 替身仅向 triggers 接口返回测试数据。
            with tarfile.open(ARCHIVE) as archive:
                archive.extractall(root, filter="data")
            cli = root / "lark-cli"
            cli.write_text("""#!/bin/sh
case "$3" in
  */triggers) printf '%s' "$TEST_TRIGGER_RESPONSE" ;;
  *) printf '%s' '{"data":{"items":[]}}' ;;
esac
""")
            cli.chmod(0o755)
            items = [{"name": f"hook_{i}", "trigger_type": "webhook", "trigger_condition": {"white_ip_list": v}}
                     for i, v in enumerate(values)]
            env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}", TEST_TRIGGER_RESPONSE=json.dumps({"data": {"items": items}}))
            result = subprocess.run(["bash", root / "scripts/generate-app-metadata.sh", "--app-id", "app_test",
                                     "--out-dir", root], env=env, capture_output=True, text=True, timeout=30)
            output = root / "automation.md"
            return result, output.read_text() if output.exists() else ""

    def test_exports_lists_without_stringifying_them(self):
        ips = ["192.0.2.1", "2001:db8::2"]
        result, text = self.generate([[], ips, "[]", json.dumps(ips)])
        self.assertEqual(result.returncode, 0, result.stderr)
        # 内联数组是合法 JSON；重复加引号会解码成字符串，无法通过断言。
        values = [json.loads(line.split(":", 1)[1]) for line in text.splitlines() if line.strip().startswith("white_ip_list:")]
        self.assertEqual(values, [[], ips, [], ips])

    def test_rejects_invalid_allowlist_without_dropping_it(self):
        result, text = self.generate([["192.0.2.1", "192.0.2.0/24"]])
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("hook_0 的 white_ip_list", result.stderr)
        self.assertFalse(text)
