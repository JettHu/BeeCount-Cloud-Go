package ops

import (
	"context"
	"errors"
	"flag"
	"path/filepath"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return flag.ErrHelp
	}
	action := args[0]
	args = args[1:]
	if action == "backup" && len(args) > 0 {
		action += " " + args[0]
		args = args[1:]
	}
	f := flag.NewFlagSet(action, flag.ContinueOnError)
	var o options
	var key, file, target string
	switch action {
	case "backup create":
		f.StringVar(&o.store, "store", "", "private backup directory")
		f.StringVar(&o.recipient, "recipient", "", "age recipients file")
		f.StringVar(&o.instance, "instance", "", "instance name")
		f.IntVar(&o.keep, "keep", 7, "local snapshots")
		f.StringVar(&o.config, "config", "", "rclone config")
		f.StringVar(&o.remote, "remote", "", "rclone remote name")
		fallthrough
	case "doctor":
		f.StringVar(&o.data, "data", "", "database directory")
	case "backup restore":
		f.StringVar(&target, "target", "", "empty destination")
		fallthrough
	case "backup verify":
		f.StringVar(&file, "cipher", "", "encrypted snapshot")
		f.StringVar(&key, "identity", "", "age identity file")
	default:
		return errors.New("unknown command or missing arguments, see --help")
	}
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	switch action {
	case "doctor":
		if o.data != "" {
			return validate(ctx, filepath.Join(o.data, store.Filename))
		}
	case "backup create":
		return o.create(ctx, time.Now())
	default:
		if file != "" && key != "" && (action == "backup verify" || target != "") {
			return restore(ctx, file, key, target)
		}
	}
	return errors.New("missing required arguments")
}
