/*
a PoC example to show how to use the kubernetes leader election package in combination
with readiness and liveness probes such that the leader can be gracefully shutdown and the follers can take over
*/
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	rl "k8s.io/client-go/tools/leaderelection/resourcelock"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
)

func main() {
	runLeaderElection()
	serveHTTP()
	log.Println("Server started on :8080")
	select {} // block forever
}

func runLeaderElection() {
	config, err := config.GetConfig()
	if err != nil {
		panic(fmt.Sprintf("failed to get kubeconfig: %v", err))
	}
	identity := fmt.Sprintf("%s-%d", os.Getenv("HOSTNAME"), os.Getpid())
	lock, err := rl.NewFromKubeconfig(
		rl.LeasesResourceLock,
		"default",                 // namespace
		"leader-election-example", // name of the lock,
		rl.ResourceLockConfig{
			Identity: identity,
		},
		config,
		time.Second*10,
	)
	if err != nil {
		panic(fmt.Sprintf("failed to create resource lock: %v", err))
	}
	le, err := leaderelection.NewLeaderElector(
		leaderelection.LeaderElectionConfig{
			Lock:          lock,
			LeaseDuration: time.Second * 15,
			RenewDeadline: time.Second * 10,
			RetryPeriod:   time.Second * 2,
			Callbacks: leaderelection.LeaderCallbacks{
				OnStartedLeading: func(ctx context.Context) {
					// if we are the leader, patch our pod and add active: true label
					log.Println("I am the leader")
					client, err := kubernetes.NewForConfig(config)
					if err != nil {
						log.Fatalf("failed to create kubernetes client: %v", err)
					}
					podName := os.Getenv("HOSTNAME")
					podNamespace := "default" // change this to your pod's namespace
					pod, err := client.CoreV1().Pods(podNamespace).Get(ctx, podName, metav1.GetOptions{})
					if err != nil {
						log.Fatalf("failed to get pod: %v", err)
					}
					pod.Labels["active"] = "true"
					_, err = client.CoreV1().Pods(podNamespace).Update(ctx, pod, metav1.UpdateOptions{})
					if err != nil {
						log.Fatalf("failed to update pod: %v", err)
					}
					os.Setenv("LEADER", "true")
				},
				OnStoppedLeading: func() {
					log.Println("I am no longer the leader")
				},
			},
		},
	)
	if err != nil {
		panic(fmt.Sprintf("failed to create leader elector: %v", err))
	}
	go le.Run(context.Background())
}
func serveHTTP() {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)

	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		hostname := os.Getenv("HOSTNAME")
		message := fmt.Sprintf("Hello from %s", hostname)
		fmt.Fprintln(w, message)
	})
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("LEADER") == "true" {
			w.WriteHeader(http.StatusOK)
			fmt.Fprintln(w, "I am the leader")
		} else {
			http.Error(w, "I am not the leader", http.StatusServiceUnavailable)
		}
	})
	serverctx, serverstopctx := context.WithCancel(context.Background())
	server := http.Server{
		Handler: r,
		Addr:    ":8080",
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	go func() {
		<-sig
		shutdownctx, cancel := context.WithTimeout(context.Background(), time.Second*30)
		defer cancel()
		go func() {
			// if timeout is exceeded, force a shutdown
			<-shutdownctx.Done()
			log.Fatal("graceful shutdown failed. terminating forcefully...")
		}()
		if err := server.Shutdown(shutdownctx); err != nil {
			log.Fatal(err)
		}
		serverstopctx()
	}()
	log.Println("starting server on :8080")
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
	<-serverctx.Done()
	log.Println("server stopped gracefully")
}
