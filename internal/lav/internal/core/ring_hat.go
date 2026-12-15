package core

// hatMul multiplies in the partial NTT domain. Adjacent factors have
// relations X^4=zeta and X^4=-zeta respectively.
func hatMul(a, b *Hat) (out Hat) {
	for k := 0; k < 32; k++ {
		var coeff [7]int64
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				coeff[i+j] += hatProduct(a[4*k+i], b[4*k+j])
			}
		}
		for i := 0; i < 3; i++ {
			hi := mulConst(coeff[4+i], hatRoots[16+k/2], QHat)
			if k%2 == 0 {
				coeff[i] += hi
			} else {
				coeff[i] -= hi
			}
		}
		for i := 0; i < 4; i++ {
			out[4*k+i] = hatReduceCoeff(coeff[i])
		}
	}
	return out
}

func hatReduce(a *Hat) {
	for i, x := range a {
		a[i] = hatReduceCoeff(x)
	}
}

func hatAdd(a, b *Hat) (out Hat) {
	for i := range out {
		out[i] = hatReduceCoeff(a[i] + b[i])
	}
	return out
}

func hatSub(a, b *Hat) (out Hat) {
	for i := range out {
		out[i] = hatReduceCoeff(a[i] - b[i])
	}
	return out
}

// The leading columns of the two structured LANES matrices are identity
// blocks. Each row therefore contributes one input polynomial directly.
func hatRow(row, x *[22]Hat, index, start int) Hat {
	out := x[index]
	for i := start; i < len(row); i++ {
		t := hatMul(&row[i], &x[i])
		for j := range out {
			out[j] += t[j]
		}
	}
	hatReduce(&out)
	return out
}
func hatB0(row, x *[22]Hat, index int) Hat { return hatRow(row, x, index, 7) }
func hatB(row, x *[22]Hat, index int) Hat  { return hatRow(row, x, 7+index, 16) }

// shortMul multiplies in Z/(2^16)[X]/(X^128+1), including signed inputs.
func shortMul(a, b *Short) (out Short) {
	var coeff [256]int16
	for i, x := range a {
		for j, y := range b {
			coeff[i+j] += x * y
		}
	}
	for i := range out {
		out[i] = coeff[i] - coeff[128+i]
	}
	return out
}
