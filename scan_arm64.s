//go:build arm64 && !purego

#include "textflag.h"

// func indexStructuralNEONAsm(b []byte, delim byte, dst []uint32) (n int, consumed int)
TEXT ·indexStructuralNEONAsm(SB), NOSPLIT, $0-72
	MOVD	b_base+0(FP), R0
	MOVD	b_len+8(FP), R1
	MOVBU	delim+24(FP), R2
	MOVD	dst_base+32(FP), R3
	MOVD	dst_len+40(FP), R4

	MOVD	$0, R13			// offset (consumed)
	MOVD	$0, R14			// count (n)

	// Broadcast structural target bytes: delim, '"', '\n', '\r'
	VMOV	R2, V0.B16
	MOVD	$0x22, R5
	VMOV	R5, V1.B16
	MOVD	$0x0A, R5
	VMOV	R5, V2.B16
	MOVD	$0x0D, R5
	VMOV	R5, V3.B16

loop32:
	SUB	R13, R1, R6		// remaining bytes in b
	CMP	$32, R6
	BLT	loop16
	SUB	R14, R4, R7		// remaining slots in dst
	CMP	$32, R7
	BLT	loop16

	VLD1.P	(R0), [V4.B16, V5.B16]

	// Compute 16-byte match mask for V4 -> V8
	VCMEQ	V0.B16, V4.B16, V8.B16
	VCMEQ	V1.B16, V4.B16, V9.B16
	VCMEQ	V2.B16, V4.B16, V10.B16
	VCMEQ	V3.B16, V4.B16, V11.B16
	VORR	V9.B16, V8.B16, V8.B16
	VORR	V11.B16, V10.B16, V10.B16
	VORR	V10.B16, V8.B16, V8.B16

	// Compute 16-byte match mask for V5 -> V12
	VCMEQ	V0.B16, V5.B16, V12.B16
	VCMEQ	V1.B16, V5.B16, V13.B16
	VCMEQ	V2.B16, V5.B16, V14.B16
	VCMEQ	V3.B16, V5.B16, V15.B16
	VORR	V13.B16, V12.B16, V12.B16
	VORR	V15.B16, V14.B16, V14.B16
	VORR	V14.B16, V12.B16, V12.B16

	// Fast skip if all 32 bytes contain zero matches
	VORR	V12.B16, V8.B16, V16.B16
	VMOV	V16.D[0], R6
	VMOV	V16.D[1], R7
	ORR	R6, R7, R8
	CBZ	R8, next32

	// Bytes 0..7
	VMOV	V8.D[0], R6
	CBZ	R6, l32_b8
l32_b0_loop:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R13, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R6, R6
	CBNZ	R6, l32_b0_loop

l32_b8:
	// Bytes 8..15
	VMOV	V8.D[1], R6
	CBZ	R6, l32_b16
	ADD	$8, R13, R15
l32_b8_loop:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R15, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R6, R6
	CBNZ	R6, l32_b8_loop

l32_b16:
	// Bytes 16..23
	VMOV	V12.D[0], R6
	CBZ	R6, l32_b24
	ADD	$16, R13, R15
l32_b16_loop:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R15, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R6, R6
	CBNZ	R6, l32_b16_loop

l32_b24:
	// Bytes 24..31
	VMOV	V12.D[1], R6
	CBZ	R6, next32
	ADD	$24, R13, R15
l32_b24_loop:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R15, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R6, R6
	CBNZ	R6, l32_b24_loop

next32:
	ADD	$32, R13, R13
	B	loop32

loop16:
	SUB	R13, R1, R6		// remaining bytes in b
	CMP	$16, R6
	BLT	done
	SUB	R14, R4, R7		// remaining slots in dst
	CMP	$16, R7
	BLT	done

	VLD1.P	(R0), [V4.B16]
	VCMEQ	V0.B16, V4.B16, V8.B16
	VCMEQ	V1.B16, V4.B16, V9.B16
	VCMEQ	V2.B16, V4.B16, V10.B16
	VCMEQ	V3.B16, V4.B16, V11.B16
	VORR	V9.B16, V8.B16, V8.B16
	VORR	V11.B16, V10.B16, V10.B16
	VORR	V10.B16, V8.B16, V8.B16

	VMOV	V8.D[0], R6
	VMOV	V8.D[1], R7
	ORR	R6, R7, R8
	CBZ	R8, next16

	CBZ	R6, l16_b8
l16_b0_loop:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R13, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R6, R6
	CBNZ	R6, l16_b0_loop

l16_b8:
	CBZ	R7, next16
	ADD	$8, R13, R15
l16_b8_loop:
	RBIT	R7, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R15, R11, R12
	MOVW	R12, (R3)(R14<<2)
	ADD	$1, R14, R14
	MOVD	$0xFF, R12
	LSL	R10, R12, R12
	BIC	R12, R7, R7
	CBNZ	R7, l16_b8_loop

next16:
	ADD	$16, R13, R13
	B	loop16

done:
	MOVD	R14, n+56(FP)
	MOVD	R13, consumed+64(FP)
	RET

// func scanQuoteCRNEONAsm(b []byte) int
TEXT ·scanQuoteCRNEONAsm(SB), NOSPLIT, $0-32
	MOVD	b_base+0(FP), R0
	MOVD	b_len+8(FP), R1
	MOVD	$0, R13			// offset

	MOVD	$0x22, R5		// '"'
	VMOV	R5, V0.B16
	MOVD	$0x0D, R5		// '\r'
	VMOV	R5, V1.B16

sq_loop32:
	SUB	R13, R1, R6
	CMP	$32, R6
	BLT	sq_loop16

	VLD1.P	(R0), [V4.B16, V5.B16]
	VCMEQ	V0.B16, V4.B16, V8.B16
	VCMEQ	V1.B16, V4.B16, V9.B16
	VORR	V9.B16, V8.B16, V8.B16

	VCMEQ	V0.B16, V5.B16, V10.B16
	VCMEQ	V1.B16, V5.B16, V11.B16
	VORR	V11.B16, V10.B16, V10.B16

	VORR	V10.B16, V8.B16, V12.B16
	VMOV	V12.D[0], R6
	VMOV	V12.D[1], R7
	ORR	R6, R7, R8
	CBNZ	R8, sq_found32

	ADD	$32, R13, R13
	B	sq_loop32

sq_found32:
	VMOV	V8.D[0], R6
	CBNZ	R6, sq_extract
	ADD	$8, R13, R13
	VMOV	V8.D[1], R6
	CBNZ	R6, sq_extract
	ADD	$8, R13, R13
	VMOV	V10.D[0], R6
	CBNZ	R6, sq_extract
	ADD	$8, R13, R13
	VMOV	V10.D[1], R6

sq_extract:
	RBIT	R6, R9
	CLZ	R9, R10
	LSR	$3, R10, R11
	ADD	R13, R11, R13
	MOVD	R13, ret+24(FP)
	RET

sq_loop16:
	SUB	R13, R1, R6
	CMP	$16, R6
	BLT	sq_done

	VLD1.P	(R0), [V4.B16]
	VCMEQ	V0.B16, V4.B16, V8.B16
	VCMEQ	V1.B16, V4.B16, V9.B16
	VORR	V9.B16, V8.B16, V8.B16

	VMOV	V8.D[0], R6
	CBNZ	R6, sq_extract
	VMOV	V8.D[1], R6
	CBZ	R6, sq_next16
	ADD	$8, R13, R13
	B	sq_extract

sq_next16:
	ADD	$16, R13, R13

sq_done:
	MOVD	R13, ret+24(FP)
	RET
