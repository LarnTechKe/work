package webui

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
)

// A periodic job's ID embeds its cron spec, so it can hold slashes and spaces.
// Deleting or retrying one by ID has to work whether or not the caller
// percent-encodes the slash.
func TestJobIDWithSlashInPath(t *testing.T) {
	pool := newTestPool(":6379")
	cleanKeyspace(schedNS, pool)
	s := NewServer(schedNS, pool, ":6666")

	const at = 1785479403
	id := "periodic:pos:payouts:*/5 * * * *:1785479400"
	encoded := url.PathEscape(id)                                    // slash as %2F
	browser := "periodic:pos:payouts:*/5%20*%20*%20*%20*:1785479400" // slash left raw

	cases := []struct{ zset, route string }{
		{"dead", "delete_dead_job"},
		{"scheduled", "delete_scheduled_job"},
		{"retry", "delete_retry_job"},
	}
	for _, c := range cases {
		for _, form := range []string{encoded, browser} {
			key := schedNS + ":" + c.zset
			conn := pool.Get()
			_, err := conn.Do("ZADD", key, at, fmt.Sprintf(`{"name":"pos:payouts","id":%q,"t":%d}`, id, at))
			conn.Close()
			assert.NoError(t, err)

			code, _, raw := call(s, "POST", fmt.Sprintf("/api/%s/%d/%s", c.route, at, form), nil)
			assert.Equal(t, 200, code, "%s %s: %s", c.route, form, raw)

			conn = pool.Get()
			left, _ := redis.Int(conn.Do("ZCARD", key))
			conn.Close()
			assert.Equal(t, 0, left, "%s %s left the job behind", c.route, form)
		}
	}

	// Retrying a dead job goes through the same path shape.
	wp := startHandlingPool(t, pool, nil, "pos:payouts")
	defer wp.Stop()
	conn := pool.Get()
	_, err := conn.Do("ZADD", schedNS+":dead", at, fmt.Sprintf(`{"name":"pos:payouts","id":%q,"t":%d}`, id, at))
	conn.Close()
	assert.NoError(t, err)
	code, _, raw := call(s, "POST", fmt.Sprintf("/api/retry_dead_job/%d/%s", at, browser), nil)
	assert.Equal(t, 200, code, "retry: %s", raw)
}
