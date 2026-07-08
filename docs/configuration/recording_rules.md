---
title: Recording rules
sort_rank: 2
---

# Defining recording rules

## Configuring rules

Prometheus supports two types of rules which may be configured and then
evaluated at regular intervals: recording rules and [alerting
rules](alerting_rules.md). To include rules in Prometheus, create a file
containing the necessary rule statements and have Prometheus load the file via
the `rule_files` field in the [Prometheus configuration](configuration.md).
Rule files use YAML.

The rule files can be reloaded at runtime by sending `SIGHUP` to the Prometheus
process. The changes are only applied if all rule files are well-formatted.

_Note about native histograms (experimental feature): Native histogram are always
recorded as gauge histograms (for now). Most cases will create gauge histograms
naturally, e.g. after `rate()`._

## Syntax-checking rules

To quickly check whether a rule file is syntactically correct without starting
a Prometheus server, you can use Prometheus's `promtool` command-line utility
tool:

```bash
promtool check rules /path/to/example.rules.yml
```

The `promtool` binary is part of the `prometheus` archive offered on the
project's [download page](https://prometheus.io/download/).

When the file is syntactically valid, the checker prints a textual
representation of the parsed rules to standard output and then exits with
a `0` return status.

If there are any syntax errors or invalid input arguments, it prints an error 
message to standard error and exits with a `1` return status.

## Recording rules

Recording rules allow you to precompute frequently needed or computationally
expensive expressions and save their result as a new set of time series.
Querying the precomputed result will then often be much faster than executing
the original expression every time it is needed. This is especially useful for
dashboards, which need to query the same expression repeatedly every time they
refresh.

Recording and alerting rules exist in a rule group. Rules within a group are
run sequentially at a regular interval, with the same evaluation time.
The names of recording rules must be
[valid metric names](https://prometheus.io/docs/concepts/data_model/#metric-names-and-labels).
The names of alerting rules must be
[valid label values](https://prometheus.io/docs/concepts/data_model/#metric-names-and-labels).

The syntax of a rule file is:

```yaml
groups:
  [ - <rule_group> ]
```

A simple example rules file would be:

```yaml
groups:
  - name: example
    rules:
    - record: code:prometheus_http_requests_total:sum
      expr: sum by (code) (prometheus_http_requests_total)
```

### `<rule_group>`
```
# The name of the group. Must be unique within a file.
name: <string>

# How often rules in the group are evaluated.
[ interval: <duration> | default = global.evaluation_interval ]

# Limit the number of alerts an alerting rule and series a recording
# rule can produce. 0 is no limit.
[ limit: <int> | default = 0 ]

# Offset the rule evaluation timestamp of this particular group by the specified duration into the past.
[ query_offset: <duration> | default = global.rule_query_offset ]

# Marks every recording rule in the group as a templated rule (see
# "Templated recording rules" below), unless a rule explicitly overrides
# it with its own 'template' field, 'true' or 'false'. An alerting rule in
# the group must set its own 'template: false' to opt out, since a group
# default of 'true' would otherwise be a validation error for that rule.
[ template: <boolean> | default = false ]

rules:
  [ - <rule> ... ]
```

### `<rule>`

The syntax for recording rules is:

```
# The name of the time series to output to. Must be a valid metric name.
record: <string>

# The PromQL expression to evaluate. Every evaluation cycle this is
# evaluated at the current time, and the result recorded as a new set of
# time series with the metric name as given by 'record'.
expr: <string>

# Labels to add or overwrite before storing the result.
labels:
  [ <labelname>: <labelvalue> ]

# Marks 'expr' and the 'labels' values above as Go templates (see
# "Templated recording rules" below) instead of a static PromQL
# expression and static label values. Only valid on recording rules.
[ template: <boolean> | default = false ]
```

The syntax for alerting rules is:

```
# The name of the alert. Must be a valid label value.
alert: <string>

# The PromQL expression to evaluate. Every evaluation cycle this is
# evaluated at the current time, and all resultant time series become
# pending/firing alerts.
expr: <string>

# Alerts are considered firing once they have been returned for this long.
# Alerts which have not yet fired for long enough are considered pending.
[ for: <duration> | default = 0s ]

# How long an alert will continue firing after the condition that triggered it
# has cleared.
[ keep_firing_for: <duration> | default = 0s ]

# Labels to add or overwrite for each alert.
labels:
  [ <labelname>: <tmpl_string> ]

# Annotations to add to each alert.
annotations:
  [ <labelname>: <tmpl_string> ]
```

See also the
[best practices for naming metrics created by recording rules](https://prometheus.io/docs/practices/rules/#recording-rules).

# Templated recording rules

A recording rule's `expr` and `labels` values can be marked as
[Go templates](https://pkg.go.dev/text/template) instead of a static PromQL
expression and static label values, by setting `template: true` on the rule
or on its owning group. This field applies to recording rules only:
whenever an alerting rule's effective `template` setting is `true`, whether
set directly on the rule or inherited from a `template: true` group default,
it is a validation error, unless the alerting rule opts back out with its
own `template: false`. Setting `template: true` on a group marks every
recording rule in that group as templated, unless an individual rule
overrides it with its own `template` field, `true` or `false`; alerting
rules in the same group must set `template: false` themselves to opt out of
that default, since the field otherwise has no meaning for them.

When a rule file is validated, for example by `promtool check rules`, a
templated `expr` and templated label values are checked for valid Go
template syntax only, not parsed as PromQL. At runtime, `expr` and each
label value are rendered as templates, and the rendered `expr` is parsed as
PromQL, at **every evaluation** of the rule, not once at load time.
This makes it possible to reference values that change over the lifetime of
a running Prometheus server, for example an environment variable or the
contents of a file mounted alongside the rule files, directly in a recording
rule's expression or labels. The rule's `record` name itself is never
templated.

The render context available to the template is deliberately minimal: it
consists of environment variables (via the `env` function) and the
following function set only. There is no `$labels`/`$value`-style data
object such as the one available to alerting rule labels and annotations,
since a recording rule's expression is rendered once per evaluation, not
once per resulting sample.

The available functions are [Sprig](http://masterminds.github.io/sprig/)'s
general-purpose template functions, plus a curated set of helpers for
things like:

* Reading the environment and local files (`env`, `readFile`).
* String and regular-expression manipulation (`regexMatch`,
  `regexReplaceAll`, `regexFindSubmatch`, `split`, `join`, and friends).
* Structured-data conversion and lookups (`toJson`/`fromJson`,
  `toYaml`/`fromYaml`, `gjson`, `jsonata`).
* Time formatting (`timeFormat` and related helpers).
* Outbound HTTP requests (`httpGet` and friends).

There are deliberately no functions for interacting with external systems
such as a shell, SSH, Kubernetes, cloud provider APIs, or issue trackers.

Some of the available functions still have side effects beyond the query
itself: `dirCreate` and `fileCreate` can write to the Prometheus server's
filesystem, and `httpGet` and `readFile` can reach out over the network or
read arbitrary files readable by the server. Rule files should therefore be
treated as trusted configuration, the same as any other file passed to
Prometheus.

Rendering a template is subject to a **5 second timeout**, after which the
evaluation fails so that a single slow or hanging function call cannot stall
the rule group's evaluation indefinitely. The timeout only bounds how long
that evaluation waits, though: a template function that is already blocked
(for example on a hung file or network read) is not forcibly interrupted and
may keep running in the background until it returns on its own. Rule
evaluation itself is not delayed any further by this, but repeated hangs can
accumulate background work over time.

Error behavior differs between load time and evaluation time:

* At load time, a templated rule's `expr` template is rendered and its
  result parsed as PromQL once, so that the rule has a valid expression
  before its first scheduled evaluation. If this initial render or parse
  fails, loading the rule group fails immediately, the same as a syntax
  error in a static rule's `expr`. Label value templates are only checked
  for valid Go template syntax at load time; they are first rendered at the
  rule's first evaluation.
* At evaluation time, a render or parse failure (for example, a template
  function returning an error, or the rendered text not being valid
  PromQL) does not stop the rule group; it marks that rule's health as
  unhealthy and its last error is reported via the `/api/v1/rules` HTTP
  API, exactly like any other rule evaluation failure. A label value that
  renders to the empty string is dropped from the resulting series rather
  than being recorded as an empty label.

Because a templated rule's expression can name different series (or none at
all) on every evaluation, Prometheus cannot reliably infer dependencies
between rules in a group that contains one: such a group is always
evaluated **sequentially**, even when concurrent rule evaluation is
otherwise enabled. Placing templated rules in their own dedicated group(s),
separate from rules you want evaluated concurrently, avoids this cost
spreading to unrelated rules.

A recording rule whose expression looks up a threshold from an environment
variable at every evaluation:

```yaml
groups:
  - name: templated-example
    rules:
      - record: instance:cpu_usage:threshold_alert
        template: true
        expr: |
          instance:cpu_usage:rate5m > {{ env "CPU_USAGE_ALERT_THRESHOLD" }}
        labels:
          tier: '{{ env "SERVICE_TIER" }}'
```

# Limiting alerts and series

A limit for alerts produced by alerting rules and series produced recording rules
can be configured per-group. When the limit is exceeded, _all_ series produced
by the rule are discarded, and if it's an alerting rule, _all_ alerts for
the rule, active, pending, or inactive, are cleared as well. The event will be
recorded as an error in the evaluation, and as such no stale markers are
written.

# Rule query offset
This is useful to ensure the underlying metrics have been received and stored in Prometheus. Metric availability delays are more likely to occur when Prometheus is running as a remote write target due to the nature of distributed systems, but can also occur when there's anomalies with scraping and/or short evaluation intervals.

# Failed rule evaluations due to slow evaluation

If a rule group hasn't finished evaluating before its next evaluation is supposed to start (as defined by the `evaluation_interval`), the next evaluation will be skipped. Subsequent evaluations of the rule group will continue to be skipped until the initial evaluation either completes or times out. When this happens, there will be a gap in the metric produced by the recording rule. The `rule_group_iterations_missed_total` metric will be incremented for each missed iteration of the rule group. 
