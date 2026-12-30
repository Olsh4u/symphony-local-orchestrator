import json
import pathlib
import subprocess
import sys
import tempfile
import unittest

class VaultTest(unittest.TestCase):
    def test_read_search_handoff(self):
        with tempfile.TemporaryDirectory() as path:
            root=pathlib.Path(path)
            (root/'Guide.md').write_text('A searchable example',encoding='utf-8')
            base=pathlib.Path(__file__).resolve().parent
            messages=[{"jsonrpc":"2.0","id":i,"method":"tools/call","params":{"name":name,"arguments":args}}
                for i,(name,args) in enumerate([
                    ("search",{"query":"searchable"}),
                    ("read",{"path":"../outside.md"}),
                    ("remember",{"track":"general","task":"test","title":"Test","summary":"Verified local test"})
                ])]
            result=subprocess.run([sys.executable,str(base/'vault_mcp.py'),path],input='\n'.join(map(json.dumps,messages))+'\n',text=True,capture_output=True,check=True)
            responses=[json.loads(line)['result'] for line in result.stdout.splitlines()]
            self.assertIn("Guide.md",responses[0]["content"][0]["text"])
            self.assertTrue(responses[1]["isError"])
            self.assertFalse(responses[2]["isError"])
            self.assertEqual(len(list((root/'Agent handoffs/general').glob('*.md'))),1)
if __name__=='__main__': unittest.main()
