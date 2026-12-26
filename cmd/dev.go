package cmd

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/client"
	"github.com/JohanLeonardoIbarra/jrun/internal/launch"
	"github.com/JohanLeonardoIbarra/jrun/internal/watcher"
)

const stopTimeout = 5 * time.Second

func init() {
	var o options
	var noWatch bool
	c := &cobra.Command{
		Use:   "dev [Archivo.java] [-- argumentos]",
		Short: "Ejecuta la app y aplica los cambios al guardar: hot swap si se puede, reinicio si no",
		RunE: func(c *cobra.Command, args []string) error {
			file, app := splitArgs(c, args)
			e, err := newEngine(file, o)
			if err != nil {
				return err
			}
			d := &dev{engine: e, args: app}
			defer func() { _ = e.conn.Close() }()
			return d.run(!noWatch)
		},
	}
	o.register(c, true)
	c.Flags().BoolVar(&noWatch, "no-watch", false, "no vigila archivos; recarga solo con 'jrun reload'")
	rootCmd.AddCommand(c)
}

type dev struct {
	*engine
	args    []string
	proc    *launch.Process
	session string
	files   *watcher.Watcher
}

func (d *dev) run(watch bool) error {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)

	var changes chan struct{}
	if watch {
		w, err := watcher.New()
		if err != nil {
			return err
		}
		defer w.Close()
		d.files = w
		changes = w.Changes
	}

	if _, _, err := d.launch(); err != nil {
		return err
	}
	if watch && d.proc == nil {
		// Aún no compila y no se conocen los módulos: se vigila todo el proyecto.
		d.files.Set(map[string]bool{d.info.Root: true})
	}
	triggers := d.attach()
	if watch {
		say("vigilando %s (Ctrl+C para salir)", d.info.Root)
	}

	for {
		var exited <-chan struct{}
		if d.proc != nil {
			exited = d.proc.Done()
		}
		select {
		case s := <-signals:
			if d.proc != nil {
				d.proc.Signal(s)
				d.proc.Stop(stopTimeout)
			}
			return nil
		case <-exited:
			say("la app terminó (código %d); esperando cambios", d.proc.Code())
			d.proc = nil
			d.closeSession()
		case <-changes:
			d.reload()
		case t, ok := <-triggers:
			if !ok {
				triggers = d.reattach()
				continue
			}
			text, good := d.reload()
			_ = t.conn.Send(client.Request{Cmd: "triggered", ID: t.id, Text: text, OK: good})
		}
	}
}

// launch compila y, solo si va bien, sustituye la app en marcha.
func (d *dev) launch() (text string, ok bool, err error) {
	rep, err := d.call("launch", func(r *client.Request) {
		r.Dev = true
		r.AppArgs = d.args
	})
	if err != nil {
		return "", false, err
	}
	if !report(rep) {
		return "no compila", false, nil
	}
	if d.proc != nil {
		d.proc.Stop(stopTimeout)
	}
	d.closeSession()
	d.session = rep.Session
	if d.files != nil {
		d.files.Set(rep.Watch)
	}
	if d.proc, err = start(rep); err != nil {
		return "", false, err
	}
	return "app iniciada", true, nil
}

func (d *dev) closeSession() {
	if d.session != "" {
		_, _ = d.conn.Call(client.Request{Cmd: "close", Session: d.session})
		d.session = ""
	}
}

func (d *dev) reload() (string, bool) {
	text, ok, err := d.apply()
	if errors.Is(err, client.ErrLost) {
		// El daemon murió: se levanta otro y la app se relanza para volver a tener hot swap.
		say("el daemon se cerró; arrancando otro")
		d.session = ""
		if err = d.connect(); err == nil {
			text, ok, err = d.launch()
		}
	}
	if err != nil {
		say("%s %v", red("error:"), err)
		return err.Error(), false
	}
	return text, ok
}

func (d *dev) apply() (string, bool, error) {
	if d.proc == nil {
		return d.launch()
	}
	rep, err := d.call("reload", func(r *client.Request) { r.Session = d.session })
	if err != nil {
		return "", false, err
	}
	if !rep.OK {
		report(rep)
		return "no compila; la app sigue con la versión anterior", false, nil
	}
	if d.files != nil {
		d.files.Set(rep.Watch)
	}
	switch rep.Action {
	case "hotswap":
		text := "hot swap: " + count(rep.Classes, "clase")
		say("%s, %d ms", green(text), rep.Millis)
		return text, true, nil
	case "resources":
		say("%s, %d ms", green("recursos actualizados"), rep.Millis)
		return "recursos actualizados", true, nil
	case "restart":
		say("%s %s", yellow("reinicio:"), rep.Reason)
		_, ok, err := d.launch()
		return "reinicio: " + rep.Reason, ok, err
	}
	return "sin cambios", true, nil
}

type trigger struct {
	conn *client.Conn
	id   string
}

// attach abre una segunda conexión por la que llegan los 'jrun reload' de otras terminales.
func (d *dev) attach() chan trigger {
	ch := make(chan trigger)
	c, err := client.Connect(d.daemon.Home, Version)
	if err == nil {
		_, err = c.Call(client.Request{Cmd: "attach", Root: d.info.Root})
	}
	if err != nil {
		say("'jrun reload' no estará disponible: %v", err)
		return nil
	}
	go func() {
		defer close(ch)
		for {
			rep, err := c.Read()
			if err != nil {
				return
			}
			if rep.Type == "trigger" {
				ch <- trigger{c, rep.ID}
			}
		}
	}()
	return ch
}

// reattach recupera el daemon si murió, para que la app no pierda el hot swap.
func (d *dev) reattach() chan trigger {
	time.Sleep(200 * time.Millisecond)
	return d.attach()
}
