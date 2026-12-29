package framework

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

// defaultTimeout is an operation's default timeout and what the operation waits for.
type defaultTimeout struct {
	duration    time.Duration
	description string
}

// WithTimeouts holds a resource's default timeouts. Embed it next to ResourceWithConfigure or ResourceWithIdentity, set
// the defaults in the constructor, and use TimeoutsBlock for the resource's timeouts block. A resource created with
// NewResourceWithIdentity sets the defaults with options such as WithCreateTimeout. An operation without a default
// doesn't poll, so it gets no timeout setting.
type WithTimeouts struct {
	create, read, update, delete defaultTimeout
}

// SetDefaultCreateTimeout sets the default create timeout. The description says what create waits for, and documents
// timeouts.create after the default.
func (w *WithTimeouts) SetDefaultCreateTimeout(d time.Duration, description string) {
	w.create = defaultTimeout{duration: d, description: description}
}

// SetDefaultReadTimeout sets the default read timeout. The description says what read waits for, and documents
// timeouts.read after the default.
func (w *WithTimeouts) SetDefaultReadTimeout(d time.Duration, description string) {
	w.read = defaultTimeout{duration: d, description: description}
}

// SetDefaultUpdateTimeout sets the default update timeout. The description says what update waits for, and documents
// timeouts.update after the default.
func (w *WithTimeouts) SetDefaultUpdateTimeout(d time.Duration, description string) {
	w.update = defaultTimeout{duration: d, description: description}
}

// SetDefaultDeleteTimeout sets the default delete timeout. The description says what delete waits for, and documents
// timeouts.delete after the default.
func (w *WithTimeouts) SetDefaultDeleteTimeout(d time.Duration, description string) {
	w.delete = defaultTimeout{duration: d, description: description}
}

// timeoutsResource is a resource that embeds WithTimeouts.
type timeoutsResource interface {
	SetDefaultCreateTimeout(time.Duration, string)
	SetDefaultReadTimeout(time.Duration, string)
	SetDefaultUpdateTimeout(time.Duration, string)
	SetDefaultDeleteTimeout(time.Duration, string)
}

// timeoutOption returns an option that calls set with the resource. It panics if the resource doesn't embed
// WithTimeouts: that's a mistake in the resource's constructor, and ignoring it would hide the missing timeout.
func timeoutOption(name string, set func(timeoutsResource)) IdentityOption {
	return func(r identifiableResource) {
		t, ok := r.(timeoutsResource)
		if !ok {
			panic(fmt.Sprintf("%T uses %s but doesn't embed framework.WithTimeouts", r, name))
		}
		set(t)
	}
}

// WithCreateTimeout sets the default create timeout, as SetDefaultCreateTimeout does. The resource must embed WithTimeouts.
func WithCreateTimeout(d time.Duration, description string) IdentityOption {
	return timeoutOption("WithCreateTimeout", func(r timeoutsResource) { r.SetDefaultCreateTimeout(d, description) })
}

// WithReadTimeout sets the default read timeout, as SetDefaultReadTimeout does. The resource must embed WithTimeouts.
func WithReadTimeout(d time.Duration, description string) IdentityOption {
	return timeoutOption("WithReadTimeout", func(r timeoutsResource) { r.SetDefaultReadTimeout(d, description) })
}

// WithUpdateTimeout sets the default update timeout, as SetDefaultUpdateTimeout does. The resource must embed WithTimeouts.
func WithUpdateTimeout(d time.Duration, description string) IdentityOption {
	return timeoutOption("WithUpdateTimeout", func(r timeoutsResource) { r.SetDefaultUpdateTimeout(d, description) })
}

// WithDeleteTimeout sets the default delete timeout, as SetDefaultDeleteTimeout does. The resource must embed WithTimeouts.
func WithDeleteTimeout(d time.Duration, description string) IdentityOption {
	return timeoutOption("WithDeleteTimeout", func(r timeoutsResource) { r.SetDefaultDeleteTimeout(d, description) })
}

// TimeoutsBlock returns the resource's timeouts block, with a setting for each operation that has a default.
func (w *WithTimeouts) TimeoutsBlock(ctx context.Context) schema.Block {
	return timeouts.Block(ctx, timeouts.Opts{
		Create:            w.create.duration > 0,
		CreateDescription: w.create.markdownDescription(),
		Read:              w.read.duration > 0,
		ReadDescription:   w.read.markdownDescription(),
		Update:            w.update.duration > 0,
		UpdateDescription: w.update.markdownDescription(),
		Delete:            w.delete.duration > 0,
		DeleteDescription: w.delete.markdownDescription(),
	})
}

// CreateTimeout returns timeouts.create from v, or the default create timeout when it isn't set.
func (w *WithTimeouts) CreateTimeout(ctx context.Context, v timeouts.Value) (time.Duration, diag.Diagnostics) {
	if w.create.duration <= 0 {
		return 0, missingDefaultTimeout("create")
	}
	return v.Create(ctx, w.create.duration)
}

// ReadTimeout returns timeouts.read from v, or the default read timeout when it isn't set.
func (w *WithTimeouts) ReadTimeout(ctx context.Context, v timeouts.Value) (time.Duration, diag.Diagnostics) {
	if w.read.duration <= 0 {
		return 0, missingDefaultTimeout("read")
	}
	return v.Read(ctx, w.read.duration)
}

// UpdateTimeout returns timeouts.update from v, or the default update timeout when it isn't set.
func (w *WithTimeouts) UpdateTimeout(ctx context.Context, v timeouts.Value) (time.Duration, diag.Diagnostics) {
	if w.update.duration <= 0 {
		return 0, missingDefaultTimeout("update")
	}
	return v.Update(ctx, w.update.duration)
}

// DeleteTimeout returns timeouts.delete from v, or the default delete timeout when it isn't set.
func (w *WithTimeouts) DeleteTimeout(ctx context.Context, v timeouts.Value) (time.Duration, diag.Diagnostics) {
	if w.delete.duration <= 0 {
		return 0, missingDefaultTimeout("delete")
	}
	return v.Delete(ctx, w.delete.duration)
}

// missingDefaultTimeout reports a resource reading a timeout it has no default for. Without the error, the timeout
// would be zero and every wait would fail at once.
func missingDefaultTimeout(operation string) diag.Diagnostics {
	var diags diag.Diagnostics
	diags.AddError("Missing Default Timeout",
		fmt.Sprintf("The resource has no default %s timeout, so timeouts.%s can't be read. "+
			"This is a bug in the provider. Please report it to the provider developers.", operation, operation))
	return diags
}

// markdownDescription documents the timeout as "Defaults to `5m`." followed by its description.
func (t defaultTimeout) markdownDescription() string {
	if t.duration <= 0 {
		return ""
	}
	desc := fmt.Sprintf("Defaults to `%s`.", formatDuration(t.duration))
	if t.description != "" {
		desc += " " + t.description
	}
	return desc
}

// formatDuration formats d as Terraform users write durations, leaving out zero minutes and seconds: `5m`, not `5m0s`.
func formatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
