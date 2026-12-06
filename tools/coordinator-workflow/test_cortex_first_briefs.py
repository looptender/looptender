"""Every brief template and agent procedure that starts or briefs an agent
puts Cortex before conversation history and names a way to reach it."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
SKILL = ROOT / 'integrations/bb-plugin-keepgoing/skills/keepgoing'


def flat(path):
    return re.sub(r'\s+', ' ', path.read_text())


class CortexFirstBriefs(unittest.TestCase):
    def test_each_brief_path_names_cortex_first_and_a_way_to_reach_it(self):
        for path in (SKILL / 'SKILL.md', SKILL / 'references/continuation-handoff.md',
                     SKILL / 'references/coordinator-workflow.md', SKILL / 'references/agent-engineering-workflow.md',
                     ROOT / 'docs/coordinating-lanes.md', ROOT / 'docs/cortex-recall.md'):
            text = flat(path)
            self.assertRegex(text, r'Cortex[- ]first|Cortex first', path.name)
            self.assertIn('cortex recall', text, path.name)

    def test_continuation_reads_cortex_before_the_predecessor(self):
        text = flat(SKILL / 'references/continuation-handoff.md')
        self.assertLess(text.index("2. Read the loop's Cortex first"), text.index("Then read the predecessor's work"))
        lanes = flat(ROOT / 'docs/coordinating-lanes.md')
        self.assertLess(lanes.index("read the project's Cortex memory first"), lanes.index("then the predecessor's title and handoff"))

    def test_paste_lines_are_fictional_and_bounded(self):
        text = (ROOT / 'docs/coordinating-lanes.md').read_text()
        section = text[text.index('## Put Cortex first in every brief'):text.index('## Keep the docs current')]
        block = section[section.index('```text') + 7:section.index('```', section.index('```text') + 7)].strip().splitlines()
        self.assertEqual(len(block), 2)
        for line in block:
            self.assertTrue(line.startswith('Cortex first: before searching'))
            self.assertLess(len(line), 400)
            self.assertNotIn('/Users/', line)


if __name__ == '__main__':
    unittest.main()
