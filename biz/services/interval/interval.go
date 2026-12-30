package interval

import (
	"sync/atomic"
	"time"

	"github.com/PBH-BTN/trunker/biz/config"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/bytedance/gopkg/util/logger"
)

var taskRunning atomic.Bool

func StartIntervalTask() {
	gopool.Go(func() {
		logger.Infof("start interval task, interval %d seconds", config.AppConfig.Tracker.IntervalTask)
		tick := time.NewTicker(time.Duration(config.AppConfig.Tracker.IntervalTask) * time.Second)
		for range tick.C {
			doIntervalTask()
		}
	})
}

var taskList = []func(){
	cleanInactivePeer,
	printStatics,
	saveDB,
}

func doIntervalTask() {
	if !taskRunning.CompareAndSwap(false, true) {
		logger.Warn("task is running, skip")
		return
	}
	defer taskRunning.Store(false)
	for _, task := range taskList {
		task()
	}
}
