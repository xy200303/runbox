import unittest

from runbox import Identity, IdentityError


class IdentityTest(unittest.TestCase):
    def test_keys_and_headers(self):
        for namespace, expected in [
            (None, '2bd806c97f0e00af1a1fc3328fa763a9269723c8db8fac4f93af71db186d6e90'),
            ('company-a', '47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe'),
            ('company-b', '5dea543f1043e2684db76f60a27f47ddd5ae656cabf3c2f8667891ea945a26b9'),
        ]:
            selector = Identity("alice", namespace)
            self.assertEqual(selector.canonical_key(), expected)
            headers = {"X-Runbox-Identity": "alice"}
            if namespace is not None:
                headers["X-Runbox-Namespace"] = namespace
            self.assertEqual(selector.headers(), headers)

        default_grp = Identity("alice", "company-a", group="default")
        self.assertEqual(
            default_grp.canonical_key(),
            "47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe",
        )
        self.assertEqual(default_grp.headers()["X-Runbox-Group"], "default")

        uni_grp = Identity("alice", "company-a", group="uni-agent")
        self.assertNotEqual(uni_grp.canonical_key(), default_grp.canonical_key())
        self.assertEqual(
            uni_grp.headers(),
            {
                "X-Runbox-Identity": "alice",
                "X-Runbox-Namespace": "company-a",
                "X-Runbox-Group": "uni-agent",
            },
        )

    def test_validation(self):
        Identity("~" * 256, "t" * 128)
        Identity("team:alice/project")
        for value in ("", " alice", "x y", "a\x00b", "名字", "x" * 257):
            with self.assertRaises(IdentityError):
                Identity(value)
        for namespace in ("", ".", "..", "a/b", "x ", "x" * 129):
            with self.assertRaises(IdentityError):
                Identity("alice", namespace)
