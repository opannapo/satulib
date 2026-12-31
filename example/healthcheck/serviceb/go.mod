module serviceb

go 1.26

require (
	github.com/lib/pq v1.12.3
	github.com/opannapo/satulib/lib/healthcheck v0.0.0
)

replace github.com/opannapo/satulib/lib/healthcheck => ./../../../lib/healthcheck
