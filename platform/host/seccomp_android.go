//go:build android

package host

/*
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <string.h>
#include <sys/syscall.h>
#include <time.h>
#include <ucontext.h>
#include <unistd.h>

#ifndef AT_FDCWD
#define AT_FDCWD (-100)
#endif
#ifndef AT_SYMLINK_NOFOLLOW
#define AT_SYMLINK_NOFOLLOW 0x100
#endif
#ifndef AT_REMOVEDIR
#define AT_REMOVEDIR 0x200
#endif

static struct sigaction legado_old_sigsys;

static void legado_set_ret(ucontext_t *uc, long res) {
#if defined(__aarch64__)
	uc->uc_mcontext.regs[0] = (unsigned long)res;
#elif defined(__arm__)
	uc->uc_mcontext.arm_r0 = (unsigned long)res;
#elif defined(__x86_64__)
	uc->uc_mcontext.gregs[REG_RAX] = (greg_t)res;
#elif defined(__i386__)
	uc->uc_mcontext.gregs[REG_EAX] = (greg_t)res;
#endif
}

static long legado_raw_result(long r) {
	return (r == -1) ? -(long)errno : r;
}

// Android's seccomp filter forbids legacy x86_64 path syscalls (open, stat, lstat,
// access, unlink, mkdir, ...) that modernc.org/libc (transpiled musl) emits on
// linux/amd64, and on older Android versions (API 29-30) also blocks optional
// newer syscalls (statx, faccessat2, fchmodat2, openat2, close_range) instead of
// returning ENOSYS. Translate legacy x86_64 syscalls to their allowed *at
// equivalents and return -ENOSYS for optional newer syscalls so musl falls back.
static void legado_on_sigsys(int sig, siginfo_t *info, void *ctx) {
	if (info != NULL && info->si_code == SYS_SECCOMP) {
		ucontext_t *uc = (ucontext_t *)ctx;
		int nr = info->si_syscall;
		int saved_errno = errno;

		// Optional newer syscalls where musl/libc expects -ENOSYS fallback.
		switch (nr) {
#ifdef __NR_statx
		case __NR_statx:
#endif
#ifdef __NR_faccessat2
		case __NR_faccessat2:
#endif
#ifdef __NR_fchmodat2
		case __NR_fchmodat2:
#endif
#ifdef __NR_openat2
		case __NR_openat2:
#endif
#ifdef __NR_close_range
		case __NR_close_range:
#endif
			legado_set_ret(uc, -ENOSYS);
			errno = saved_errno;
			return;
		default:
			break;
		}

#if defined(__x86_64__)
		long a1 = (long)uc->uc_mcontext.gregs[REG_RDI];
		long a2 = (long)uc->uc_mcontext.gregs[REG_RSI];
		long a3 = (long)uc->uc_mcontext.gregs[REG_RDX];
		long r = 0;
		int handled = 1;

		switch (nr) {
		case __NR_open:
			r = syscall(__NR_openat, (long)AT_FDCWD, a1, a2, a3);
			break;
		case __NR_creat:
			r = syscall(__NR_openat, (long)AT_FDCWD, a1, (long)(O_CREAT | O_WRONLY | O_TRUNC), a2);
			break;
		case __NR_stat:
			r = syscall(__NR_newfstatat, (long)AT_FDCWD, a1, a2, (long)0);
			break;
		case __NR_lstat:
			r = syscall(__NR_newfstatat, (long)AT_FDCWD, a1, a2, (long)AT_SYMLINK_NOFOLLOW);
			break;
		case __NR_access:
			r = syscall(__NR_faccessat, (long)AT_FDCWD, a1, a2, (long)0);
			break;
		case __NR_mkdir:
			r = syscall(__NR_mkdirat, (long)AT_FDCWD, a1, a2);
			break;
		case __NR_rmdir:
			r = syscall(__NR_unlinkat, (long)AT_FDCWD, a1, (long)AT_REMOVEDIR);
			break;
		case __NR_unlink:
			r = syscall(__NR_unlinkat, (long)AT_FDCWD, a1, (long)0);
			break;
		case __NR_rename:
			r = syscall(__NR_renameat, (long)AT_FDCWD, a1, (long)AT_FDCWD, a2);
			break;
		case __NR_chmod:
			r = syscall(__NR_fchmodat, (long)AT_FDCWD, a1, a2, (long)0);
			break;
		case __NR_chown:
			r = syscall(__NR_fchownat, (long)AT_FDCWD, a1, a2, a3, (long)0);
			break;
		case __NR_lchown:
			r = syscall(__NR_fchownat, (long)AT_FDCWD, a1, a2, a3, (long)AT_SYMLINK_NOFOLLOW);
			break;
		case __NR_readlink:
			r = syscall(__NR_readlinkat, (long)AT_FDCWD, a1, a2, a3);
			break;
		case __NR_link:
			r = syscall(__NR_linkat, (long)AT_FDCWD, a1, (long)AT_FDCWD, a2, (long)0);
			break;
		case __NR_symlink:
			r = syscall(__NR_symlinkat, a1, (long)AT_FDCWD, a2);
			break;
		case __NR_pipe:
			r = syscall(__NR_pipe2, a1, (long)0);
			break;
		case __NR_dup2:
			if (a1 == a2) {
				r = syscall(__NR_fcntl, a1, (long)F_GETFL);
				if (r != -1) {
					r = a2;
				}
			} else {
				r = syscall(__NR_dup3, a1, a2, (long)0);
			}
			break;
		case __NR_poll: {
			int timeout_ms = (int)a3;
			struct timespec ts;
			struct timespec *tsp = NULL;
			if (timeout_ms >= 0) {
				ts.tv_sec = timeout_ms / 1000;
				ts.tv_nsec = (timeout_ms % 1000) * 1000000L;
				tsp = &ts;
			}
			r = syscall(__NR_ppoll, a1, a2, tsp, NULL, (long)8);
			break;
		}
		default:
			handled = 0;
			break;
		}

		if (handled) {
			long res = legado_raw_result(r);
			legado_set_ret(uc, res);
			errno = saved_errno;
			return;
		}
#endif
		errno = saved_errno;
	}

	if (legado_old_sigsys.sa_flags & SA_SIGINFO) {
		if (legado_old_sigsys.sa_sigaction != NULL) {
			legado_old_sigsys.sa_sigaction(sig, info, ctx);
			return;
		}
	} else if (legado_old_sigsys.sa_handler != SIG_DFL && legado_old_sigsys.sa_handler != SIG_IGN) {
		legado_old_sigsys.sa_handler(sig);
		return;
	}
	signal(SIGSYS, SIG_DFL);
	raise(SIGSYS);
}

__attribute__((constructor)) static void legado_install_sigsys(void) {
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_sigaction = legado_on_sigsys;
	sa.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_RESTART;
	sigemptyset(&sa.sa_mask);
	sigaction(SIGSYS, &sa, &legado_old_sigsys);
}
*/
import "C"
