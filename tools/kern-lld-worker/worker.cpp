// One host-specific LLD per session. Only the parent constructs link jobs.
// KERNLLD1 followed by newline, then decimal length, newline and that many
// bytes of a private argument file path. The file contains NUL-ended argv
// entries. Reply '1' on success. Errors retire the process.
#include <lld/Common/Driver.h>
#include <llvm/Support/MemoryBuffer.h>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>

#ifdef __APPLE__
LLD_HAS_DRIVER(macho)
static const lld::DriverDef driver{lld::Darwin, &lld::macho::link};
static const char *name = "ld64.lld";
#else
LLD_HAS_DRIVER(elf)
static const lld::DriverDef driver{lld::Gnu, &lld::elf::link};
static const char *name = "ld.lld";
#endif

static bool linkFile(const char *path) {
    auto file = llvm::MemoryBuffer::getFile(path);
    if (!file || !(*file)->getBufferSize()) return false;
    auto bytes = (*file)->getBuffer();
    std::vector<const char *> args{name, "--threads=1"};
    while (!bytes.empty()) {
        auto n = bytes.find('\0');
        if (n == 0 || n == llvm::StringRef::npos || bytes.front() == '@') return false;
        args.push_back(bytes.data());
        bytes = bytes.drop_front(n + 1);
    }
    auto result = lld::lldMain(args, llvm::errs(), llvm::errs(), {driver});
    if (!result.canRunAgain) std::_Exit(1);
    return result.retCode == 0;
}

int main(int argc, char **argv) {
#ifdef __APPLE__
    if (argc != 2 || strcmp(argv[1], "aarch64-apple-macosx")) return 2;
#else
    if (argc != 2 || strcmp(argv[1], "x86_64-unknown-linux-gnu")) return 2;
#endif
    int replies = dup(STDOUT_FILENO);
    if (replies < 0 || dup2(STDERR_FILENO, STDOUT_FILENO) < 0) return 2;
    char header[16];
    if (!fgets(header, sizeof header, stdin) || strcmp(header, "KERNLLD1\n")) return 2;
    for (;;) {
        int c = getchar();
        if (c == EOF) return ferror(stdin) ? 2 : 0;
        unsigned n = 0;
        while (c != '\n') {
            if (c < '0' || c > '9') return 2;
            n = n * 10 + (c - '0');
            if (n > 4096) return 2;
            c = getchar();
        }
        std::string path(n, '\0');
        if (!n || fread(path.data(), 1, n, stdin) != n || path.front() != '/' ||
            path.find('\0') != std::string::npos) return 2;
        if (!linkFile(path.c_str())) return 1;
        if (write(replies, "1", 1) != 1) return 1;
    }
}
