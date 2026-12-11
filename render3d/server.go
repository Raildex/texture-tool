package render3d

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/Raildex/texture-tool/pbr"
)

// Request is one line of JSON sent to the preview server.
type Request struct {
	Op   string      `json:"op"` // "set", "env" or "render"
	Set  pbr.SetSpec `json:"set,omitempty"`
	Env  string      `json:"env,omitempty"` // preset name or file path
	View View        `json:"view,omitempty"`
}

// Responses: 'O' (ok), 'E' + uint32 length + message, or
// 'F' + uint32 width + uint32 height + RGBA bytes.

// Serve answers requests from in until it is closed. It must run on the
// main OS thread because it owns the OpenGL context.
func Serve(in io.Reader, out io.Writer) error {
	r, err := NewRenderer()
	if err != nil {
		return err
	}
	defer r.Close()
	w := bufio.NewWriter(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	fail := func(err error) error {
		msg := []byte(err.Error())
		w.WriteByte('E')
		binary.Write(w, binary.LittleEndian, uint32(len(msg)))
		w.Write(msg)
		return w.Flush()
	}
	for sc.Scan() {
		var req Request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			if err := fail(err); err != nil {
				return err
			}
			continue
		}
		var err error
		switch req.Op {
		case "set":
			err = r.LoadSet(req.Set)
		case "env":
			var e *Env
			if e, err = LoadEnv(req.Env); err == nil {
				r.SetEnv(e)
			}
		case "render":
			var img *image.NRGBA
			if img, err = r.Render(req.View); err == nil {
				w.WriteByte('F')
				binary.Write(w, binary.LittleEndian, [2]uint32{uint32(img.Rect.Dx()), uint32(img.Rect.Dy())})
				w.Write(img.Pix)
				if err := w.Flush(); err != nil {
					return err
				}
				continue
			}
		default:
			err = fmt.Errorf("unknown op %q", req.Op)
		}
		if err != nil {
			if err := fail(err); err != nil {
				return err
			}
			continue
		}
		w.WriteByte('O')
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Client runs the preview server as a child process ("<self> preview-server").
// Its methods are safe for concurrent use.
type Client struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr bytes.Buffer
}

// StartClient launches the server.
func StartClient() (*Client, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := &Client{cmd: exec.Command(exe, "preview-server")}
	c.cmd.Stderr = &c.stderr
	if c.in, err = c.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.out = bufio.NewReaderSize(out, 1<<20)
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	return c, nil
}

// Close stops the server.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.in.Close()
	c.cmd.Wait()
}

func (c *Client) call(req Request) (image.Image, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := c.in.Write(append(data, '\n')); err != nil {
		return nil, c.died(err)
	}
	kind, err := c.out.ReadByte()
	if err != nil {
		return nil, c.died(err)
	}
	switch kind {
	case 'O':
		return nil, nil
	case 'E':
		var n uint32
		if err := binary.Read(c.out, binary.LittleEndian, &n); err != nil {
			return nil, c.died(err)
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(c.out, msg); err != nil {
			return nil, c.died(err)
		}
		return nil, fmt.Errorf("%s", msg)
	case 'F':
		var size [2]uint32
		if err := binary.Read(c.out, binary.LittleEndian, &size); err != nil {
			return nil, c.died(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, int(size[0]), int(size[1])))
		if _, err := io.ReadFull(c.out, img.Pix); err != nil {
			return nil, c.died(err)
		}
		return img, nil
	}
	return nil, fmt.Errorf("preview server: bad response %q", kind)
}

func (c *Client) died(err error) error {
	if s := bytes.TrimSpace(c.stderr.Bytes()); len(s) > 0 {
		return fmt.Errorf("preview server: %v: %s", err, s)
	}
	return fmt.Errorf("preview server: %w", err)
}

// SetTextures loads a texture set into the preview.
func (c *Client) SetTextures(spec pbr.SetSpec) error {
	_, err := c.call(Request{Op: "set", Set: spec})
	return err
}

// SetEnv selects an environment preset or file.
func (c *Client) SetEnv(name string) error {
	_, err := c.call(Request{Op: "env", Env: name})
	return err
}

// Render draws a frame.
func (c *Client) Render(v View) (image.Image, error) {
	return c.call(Request{Op: "render", View: v})
}
