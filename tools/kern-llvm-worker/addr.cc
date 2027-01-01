// Clang emits .llvm_addrsig on ELF. LLVM 18's C API has no setter.
#include <llvm/Target/TargetMachine.h>
#include <llvm-c/TargetMachine.h>

extern "C" void enable_addr(LLVMTargetMachineRef machine) {
    reinterpret_cast<llvm::TargetMachine *>(machine)->Options.EmitAddrsig = true;
}
