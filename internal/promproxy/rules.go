package promproxy

import (
	"fmt"
	"net/http"
	"net/url"
)

type requestContext struct {
	request     *http.Request
	query       url.Values
	form        url.Values
	formPresent bool
}

type requestTransform interface {
	transform(*requestContext) error
}

type metricAliasTransform struct {
	aliases map[string]string
}

func (t metricAliasTransform) transform(ctx *requestContext) error {
	rewriteMetricValues(ctx.query, t.aliases)
	if ctx.formPresent {
		rewriteMetricValues(ctx.form, t.aliases)
	}
	return nil
}

func rewriteMetricValues(values url.Values, aliases map[string]string) {
	for _, key := range []string{"query", "match[]"} {
		for i, value := range values[key] {
			values[key][i] = rewritePromQL(value, aliases)
		}
	}
}

type headerTransform struct {
	set    map[string]string
	remove []string
}

func (t headerTransform) transform(ctx *requestContext) error {
	for _, key := range t.remove {
		ctx.request.Header.Del(key)
	}
	for key, value := range t.set {
		ctx.request.Header.Set(key, value)
	}
	return nil
}

type basicAuthTransform struct {
	username string
	password string
}

func (t basicAuthTransform) transform(ctx *requestContext) error {
	if t.username == "" {
		return nil
	}
	if t.password == "" {
		return fmt.Errorf("basic_auth password is empty")
	}
	ctx.request.SetBasicAuth(t.username, t.password)
	return nil
}
