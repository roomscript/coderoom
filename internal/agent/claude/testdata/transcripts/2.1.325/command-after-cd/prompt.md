model: haiku
---
Make exactly two Bash calls, one after the other, never in parallel. First run exactly mkdir -p sub && cd sub. After it finishes, run exactly echo hello > cd-output.txt. Do not use other tools. Then reply only OK.
