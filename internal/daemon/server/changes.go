package server

import (
	"sort"
	"strings"
	"sync"
	"time"

	pb "github.com/watchfire-io/watchfire/proto"
)

// Topics of a change (v12). See Change in the proto.
const (
	topicTasks    = "tasks"
	topicSessions = "sessions"
	topicProject  = "project"
)

// changeWindow gathers changes that come close together into one message.
const changeWindow = 150 * time.Millisecond

// changeHub tells subscribers what changed. A subscriber that is slow gets
// its changes merged, never dropped: missing one would leave a client showing
// something old until its next slow poll.
type changeHub struct {
	mu   sync.Mutex
	subs map[*changeSub]struct{}
}

type changeSub struct {
	mu      sync.Mutex
	pending map[string]map[string]bool // project ID → topics
	wake    chan struct{}
}

func newChangeHub() *changeHub { return &changeHub{subs: map[*changeSub]struct{}{}} }

// publish is nil-safe: services under test have no hub.
func (h *changeHub) publish(projectID string, topics ...string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		s.add(projectID, topics)
	}
}

func (s *changeSub) add(projectID string, topics []string) {
	s.mu.Lock()
	if s.pending[projectID] == nil {
		s.pending[projectID] = map[string]bool{}
	}
	for _, t := range topics {
		s.pending[projectID][t] = true
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *changeSub) take() []*pb.Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*pb.Change, 0, len(s.pending))
	for id, topics := range s.pending {
		c := &pb.Change{ProjectId: id}
		for t := range topics {
			c.Topics = append(c.Topics, t)
		}
		sort.Strings(c.Topics)
		out = append(out, c)
	}
	s.pending = map[string]map[string]bool{}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectId < out[j].ProjectId })
	return out
}

func (h *changeHub) subscribe() (sub *changeSub, unsubscribe func()) {
	s := &changeSub{pending: map[string]map[string]bool{}, wake: make(chan struct{}, 1)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s, func() {
		h.mu.Lock()
		delete(h.subs, s)
		h.mu.Unlock()
	}
}

// publishCall reports what a successful call may have changed that no file
// watcher sees: the list of projects, approved checks, an app being run.
func (h *changeHub) publishCall(method string) {
	service, name, ok := strings.Cut(strings.TrimPrefix(method, "/watchfire."), "/")
	if !ok || strings.HasPrefix(name, "Get") || strings.HasPrefix(name, "List") || strings.HasPrefix(name, "Suggest") {
		return
	}
	switch service {
	case "ProjectService":
		h.publish("", topicProject, topicTasks)
	case "TaskService", "ReviewService", "SessionService", "BranchService":
		h.publish("", topicTasks, topicSessions)
	}
}

// SubscribeChanges implements DaemonService.
func (s *daemonService) SubscribeChanges(_ *pb.SubscribeChangesRequest, stream pb.DaemonService_SubscribeChangesServer) error {
	if s.changes == nil {
		<-stream.Context().Done()
		return nil
	}
	sub, cancel := s.changes.subscribe()
	defer cancel()
	// The client reads everything once when it sees this, so nothing that
	// changed before the subscription is missed.
	if err := stream.Send(&pb.Change{}); err != nil {
		return err
	}
	for {
		select {
		case <-stream.Context().Done():
			return nil
		case <-sub.wake:
		}
		select {
		case <-stream.Context().Done():
			return nil
		case <-time.After(changeWindow):
		}
		for _, c := range sub.take() {
			if err := stream.Send(c); err != nil {
				return err
			}
		}
	}
}
