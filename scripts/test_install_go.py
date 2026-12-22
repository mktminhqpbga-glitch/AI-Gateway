import hashlib
from importlib.util import module_from_spec, spec_from_file_location
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch


spec = spec_from_file_location("go_installer", Path(__file__).with_name("install-go.py"))
installer = module_from_spec(spec)
spec.loader.exec_module(installer)
GO_VERSION = "1.26.11"


def fixture_bundle():
    bundle = io.BytesIO()
    script = f"#!/bin/sh\necho 'go version go{GO_VERSION} darwin/arm64'\n".encode()
    with tarfile.open(fileobj=bundle, mode="w:gz") as archive:
        binary = tarfile.TarInfo("go/bin/go")
        binary.mode = 0o755
        binary.size = len(script)
        archive.addfile(binary, io.BytesIO(script))
    return bundle.getvalue()


class InstallGoTest(unittest.TestCase):
    def test_selects_matching_release_and_reuses_cached_binary(self):
        bundle = fixture_bundle()
        filename = f"go{GO_VERSION}.darwin-arm64.tar.gz"
        catalog = [{"version": f"go{GO_VERSION}", "stable": True, "files": [
            {"filename": filename, "kind": "archive", "sha256": hashlib.sha256(bundle).hexdigest()},
        ]}]

        def fetch(url, path):
            if url == installer.DOWNLOADS + "?mode=json&include=all":
                path.write_text(json.dumps(catalog))
            else:
                self.assertEqual(url, installer.DOWNLOADS + filename)
                path.write_bytes(bundle)

        with tempfile.TemporaryDirectory() as directory, \
                patch.object(installer.platform, "system", return_value="Darwin"), \
                patch.object(installer.platform, "machine", return_value="arm64"), \
                patch.object(installer, "download", side_effect=fetch) as download:
            tools = Path(directory)
            binary = installer.install_release(tools, GO_VERSION)
            self.assertEqual(binary, tools / f"go-{GO_VERSION}" / "go/bin/go")
            self.assertTrue(installer.usable_go(binary, (1, 26, 11)))
            self.assertEqual(installer.install_release(tools, GO_VERSION), binary)
            self.assertEqual(download.call_count, 2)

            # A catalog checksum mismatch must never publish a toolchain.
            isolated = tools / "checksum-test"
            catalog[0]["files"][0]["sha256"] = "0" * 64
            with self.assertRaisesRegex(ValueError, "SHA-256 verification failed"):
                installer.install_release(isolated, GO_VERSION)
            self.assertFalse((isolated / f"go-{GO_VERSION}").exists())

    def test_reads_backend_version_and_reuses_sufficient_existing_go(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(installer, "install_release") as install:
            local = Path(directory)
            mod = local / "go.mod"
            mod.write_text(f"module fake\n\ngo {GO_VERSION}\n")
            go = local / "go"
            go.write_text("#!/bin/sh\necho 'go version go1.27.1 linux/amd64'\n")
            go.chmod(0o755)
            with patch.object(installer.shutil, "which", return_value=str(go)):
                self.assertEqual(installer.ensure_go(mod, local), go)
            install.assert_not_called()


if __name__ == "__main__":
    unittest.main()
