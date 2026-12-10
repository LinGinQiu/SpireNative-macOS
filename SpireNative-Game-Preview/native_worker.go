package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"
)

const workerReplyLimit = 4 << 20

var errWorkerTimeout = errors.New("等待原生推理超时")

type workerMessage struct {
	score
	Ready       bool `json:"ready"`
	Rejected    bool `json:"rejected"`
	CharacterID int  `json:"character_id"`
}

type workerExchange struct {
	message workerMessage
	err     error
}

// The pilot serializes calls to one worker. An interrupted exchange requires
// a fresh process, so a late reply can never be reused for another observation.
type nativeWorker struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
}

func startNativeWorker(engine, graph string, characterID int) (*nativeWorker, error) {
	cmd := exec.Command(engine, "--worker", graph)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	replies := bufio.NewScanner(output)
	replies.Buffer(make([]byte, 32<<10), workerReplyLimit)
	w := &nativeWorker{cmd: cmd, input: input, output: replies}
	loadTimeout := 15 * time.Second
	if runtime.GOOS == "windows" {
		// Both FP32 profiles must load before the worker reports ready.
		loadTimeout = 75 * time.Second
	}
	hello, err := w.exchange(nil, loadTimeout)
	if err == nil && hello.Ready && hello.CharacterID == characterID {
		return w, nil
	}
	w.stop()
	if err == nil {
		err = errors.New("原生后端未就绪或模型角色不匹配")
	} else if errors.Is(err, errWorkerTimeout) {
		err = fmt.Errorf("模型加载在 %s 内未完成：%w", loadTimeout, err)
	}
	return nil, err
}

func (w *nativeWorker) roundTrip(frame []byte) (workerMessage, error) {
	if frame != nil {
		var header [4]byte
		binary.LittleEndian.PutUint32(header[:], uint32(len(frame)))
		if _, err := w.input.Write(header[:]); err != nil {
			return workerMessage{}, err
		}
		if _, err := w.input.Write(frame); err != nil {
			return workerMessage{}, err
		}
	}
	if !w.output.Scan() {
		if err := w.output.Err(); err != nil {
			return workerMessage{}, err
		}
		return workerMessage{}, io.ErrUnexpectedEOF
	}
	var result workerMessage
	err := json.Unmarshal(w.output.Bytes(), &result)
	return result, err
}

func (w *nativeWorker) exchange(frame []byte, limit time.Duration) (workerMessage, error) {
	finished := make(chan workerExchange, 1)
	go func() {
		message, err := w.roundTrip(frame)
		finished <- workerExchange{message, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case result := <-finished:
		return result.message, result.err
	case <-timer.C:
		_ = w.cmd.Process.Kill()
		<-finished
		return workerMessage{}, errWorkerTimeout
	}
}

func (w *nativeWorker) stop() {
	_ = w.input.Close()
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
}
