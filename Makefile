# Convenience for people used to make: every target runs the Task target of the
# same name, e.g. `make test` runs `task test`. The real definitions live in
# Taskfile.yml, which also works on Windows (where make usually is not installed).

.DEFAULT_GOAL := help

help:
	@task --list

%:
	@task $@

.PHONY: help
