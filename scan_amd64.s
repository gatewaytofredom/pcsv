//go:build amd64 && !purego

#include "textflag.h"

// Read-only SIMD constants.
DATA constQuote<>+0(SB)/1, $0x22
GLOBL constQuote<>(SB), RODATA|NOPTR, $1

DATA constNL<>+0(SB)/1, $0x0a
GLOBL constNL<>(SB), RODATA|NOPTR, $1

DATA constCR<>+0(SB)/1, $0x0d
GLOBL constCR<>(SB), RODATA|NOPTR, $1

DATA constQuote16<>+0(SB)/8, $0x2222222222222222
DATA constQuote16<>+8(SB)/8, $0x2222222222222222
GLOBL constQuote16<>(SB), RODATA|NOPTR, $16

DATA constNL16<>+0(SB)/8, $0x0a0a0a0a0a0a0a0a
DATA constNL16<>+8(SB)/8, $0x0a0a0a0a0a0a0a0a
GLOBL constNL16<>(SB), RODATA|NOPTR, $16

DATA constCR16<>+0(SB)/8, $0x0d0d0d0d0d0d0d0d
DATA constCR16<>+8(SB)/8, $0x0d0d0d0d0d0d0d0d
GLOBL constCR16<>(SB), RODATA|NOPTR, $16

// func cpuHasAVX2() bool
TEXT ·cpuHasAVX2(SB), NOSPLIT, $0-1
	// Ensure CPUID supports leaf 7.
	XORL AX, AX
	CPUID
	CMPL AX, $7
	JB   no_avx2

	// Leaf 1: check ECX bit 27 (OSXSAVE) and bit 28 (AVX).
	MOVL $1, AX
	CPUID
	ANDL $0x18000000, CX
	CMPL CX, $0x18000000
	JNE  no_avx2

	// XGETBV(0): check EAX bits 1 (XMM) and 2 (YMM) are enabled by OS.
	XORL CX, CX
	XGETBV
	ANDL $0x6, AX
	CMPL AX, $0x6
	JNE  no_avx2

	// Leaf 7, subleaf 0: check EBX bit 5 (AVX2).
	MOVL $7, AX
	XORL CX, CX
	CPUID
	ANDL $0x20, BX
	JZ   no_avx2

	MOVB $1, ret+0(FP)
	RET

no_avx2:
	MOVB $0, ret+0(FP)
	RET

// func indexStructuralAVX2Asm(b []byte, delim byte, dst []uint32) (n int, consumed int)
// Scans full 32-byte chunks of b while offset+32 <= len(b) && count+32 <= len(dst),
// recording byte offsets matching {delim, '"', '\n', '\r'} into dst.
TEXT ·indexStructuralAVX2Asm(SB), NOSPLIT, $0-72
	MOVQ b_base+0(FP), SI
	MOVQ b_len+8(FP), CX
	MOVQ dst_base+32(FP), DI
	MOVQ dst_len+40(FP), R9
	XORQ DX, DX                // offset in b
	XORQ R8, R8                // count written to dst

	CMPQ CX, $32
	JB   done_no_ymm
	CMPQ R9, $32
	JB   done_no_ymm

	SUBQ $32, CX               // maxOffset = len(b) - 32
	SUBQ $32, R9               // maxCount  = len(dst) - 32

	MOVBQZX      delim+24(FP), AX
	MOVD         AX, X0
	VPBROADCASTB X0, Y0                  // delim
	VPBROADCASTB constQuote<>(SB), Y1    // 0x22 '"'
	VPBROADCASTB constNL<>(SB), Y2       // 0x0A '\n'
	VPBROADCASTB constCR<>(SB), Y3       // 0x0D '\r'

loop:
	VMOVDQU   (SI)(DX*1), Y4
	VPCMPEQB  Y0, Y4, Y5
	VPCMPEQB  Y1, Y4, Y6
	VPOR      Y5, Y6, Y5
	VPCMPEQB  Y2, Y4, Y7
	VPCMPEQB  Y3, Y4, Y4
	VPOR      Y7, Y4, Y4
	VPOR      Y5, Y4, Y4
	VPMOVMSKB Y4, AX
	TESTL     AX, AX
	JZ        next

bitloop:
	BSFL  AX, BX
	LEAL  (DX)(BX*1), R10
	MOVL  R10, (DI)(R8*4)
	INCQ  R8
	LEAL  -1(AX), BX
	ANDL  BX, AX
	JNZ   bitloop

next:
	ADDQ $32, DX
	CMPQ DX, CX
	JA   done
	CMPQ R8, R9
	JBE  loop

done:
	VZEROUPPER
done_no_ymm:
	MOVQ R8, n+56(FP)
	MOVQ DX, consumed+64(FP)
	RET

// func indexStructuralSSE2Asm(b []byte, delim byte, dst []uint32) (n int, consumed int)
// Scans full 16-byte chunks of b while offset+16 <= len(b) && count+16 <= len(dst),
// recording byte offsets matching {delim, '"', '\n', '\r'} into dst.
TEXT ·indexStructuralSSE2Asm(SB), NOSPLIT, $0-72
	MOVQ b_base+0(FP), SI
	MOVQ b_len+8(FP), CX
	MOVQ dst_base+32(FP), DI
	MOVQ dst_len+40(FP), R9
	XORQ DX, DX                // offset in b
	XORQ R8, R8                // count written to dst

	CMPQ CX, $16
	JB   done
	CMPQ R9, $16
	JB   done

	SUBQ $16, CX               // maxOffset = len(b) - 16
	SUBQ $16, R9               // maxCount  = len(dst) - 16

	MOVBQZX    delim+24(FP), AX
	MOVQ       $0x0101010101010101, BX
	IMULQ      BX, AX
	MOVQ       AX, X0
	PUNPCKLQDQ X0, X0                    // delim in all 16 bytes
	MOVOU      constQuote16<>(SB), X1    // 0x22 '"'
	MOVOU      constNL16<>(SB), X2       // 0x0A '\n'
	MOVOU      constCR16<>(SB), X3       // 0x0D '\r'

loop:
	MOVOU    (SI)(DX*1), X4
	MOVO     X4, X5
	PCMPEQB  X0, X5
	MOVO     X4, X6
	PCMPEQB  X1, X6
	POR      X6, X5
	MOVO     X4, X7
	PCMPEQB  X2, X7
	PCMPEQB  X3, X4
	POR      X7, X4
	POR      X5, X4
	PMOVMSKB X4, AX
	TESTL    AX, AX
	JZ       next

bitloop:
	BSFL  AX, BX
	LEAL  (DX)(BX*1), R10
	MOVL  R10, (DI)(R8*4)
	INCQ  R8
	LEAL  -1(AX), BX
	ANDL  BX, AX
	JNZ   bitloop

next:
	ADDQ $16, DX
	CMPQ DX, CX
	JA   done
	CMPQ R8, R9
	JBE  loop

done:
	MOVQ R8, n+56(FP)
	MOVQ DX, consumed+64(FP)
	RET

// func scanQuoteCRAVX2Asm(b []byte) int
// Scans full 32-byte chunks of b for '"' or '\r'.
// Returns index of first match, or len(b)&^31 if none in full chunks.
TEXT ·scanQuoteCRAVX2Asm(SB), NOSPLIT, $0-32
	MOVQ b_base+0(FP), SI
	MOVQ b_len+8(FP), CX
	XORQ DX, DX
	ANDQ $-32, CX
	JZ   done

	VPBROADCASTB constQuote<>(SB), Y0 // 0x22 '"'
	VPBROADCASTB constCR<>(SB), Y1    // 0x0D '\r'

loop:
	VMOVDQU   (SI)(DX*1), Y2
	VPCMPEQB  Y0, Y2, Y3
	VPCMPEQB  Y1, Y2, Y4
	VPOR      Y3, Y4, Y3
	VPMOVMSKB Y3, AX
	TESTL     AX, AX
	JNZ       found

	ADDQ $32, DX
	CMPQ DX, CX
	JB   loop

	VZEROUPPER
done:
	MOVQ DX, ret+24(FP)
	RET

found:
	BSFL AX, AX
	ADDQ AX, DX
	VZEROUPPER
	MOVQ DX, ret+24(FP)
	RET

// func scanQuoteCRSSE2Asm(b []byte) int
// Scans full 16-byte chunks of b for '"' or '\r'.
// Returns index of first match, or len(b)&^15 if none in full chunks.
TEXT ·scanQuoteCRSSE2Asm(SB), NOSPLIT, $0-32
	MOVQ b_base+0(FP), SI
	MOVQ b_len+8(FP), CX
	XORQ DX, DX
	ANDQ $-16, CX
	JZ   done

	MOVOU constQuote16<>(SB), X0 // 0x22 '"'
	MOVOU constCR16<>(SB), X1    // 0x0D '\r'

loop:
	MOVOU    (SI)(DX*1), X2
	MOVO     X2, X3
	PCMPEQB  X0, X3
	PCMPEQB  X1, X2
	POR      X3, X2
	PMOVMSKB X2, AX
	TESTL    AX, AX
	JNZ      found

	ADDQ $16, DX
	CMPQ DX, CX
	JB   loop

done:
	MOVQ DX, ret+24(FP)
	RET

found:
	BSFL AX, AX
	ADDQ AX, DX
	MOVQ DX, ret+24(FP)
	RET
